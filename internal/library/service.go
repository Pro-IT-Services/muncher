package library

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"muncher/internal/activity"
	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/events"
	"muncher/internal/jobs"
)

// Job kinds and scheduled tasks owned by this package.
const (
	KindScan     = "library.scan"
	KindScanAll  = "library.scan_all"
	TaskScanAll  = "library.scan_all"
	ScanInterval = 6 * time.Hour
)

// ValidationError is a problem with what an admin submitted.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &ValidationError{fmt.Sprintf(format, a...)} }

// Service manages libraries.
type Service struct {
	Store    db.Store
	Runner   *jobs.Runner
	Activity *activity.Log
	Bus      *events.Bus
	Log      *slog.Logger
	Scanner  *Scanner
	// PathsChanged is called after library folders change (the watcher reloads).
	PathsChanged func()
	// AfterScan is called after a successful scan (metadata for new titles).
	AfterScan func(ctx context.Context, libraryID string, res Result)
}

// ScanPayload is the payload of a scan job.
type ScanPayload struct {
	LibraryID string `json:"libraryId"`
}

// Register adds the scan job kinds and the periodic scan to the runner.
func (s *Service) Register(r *jobs.Runner, sch *jobs.Scheduler) {
	s.registerBookDigests(r)
	r.Register(KindScan, jobs.KindConfig{
		Concurrency: 1, // one scan at a time keeps the database writer free for everything else
		Timeout:     6 * time.Hour,
		Handler: func(ctx context.Context, j *domain.Job, p *jobs.Progress) error {
			var pl ScanPayload
			if err := json.Unmarshal([]byte(j.Payload), &pl); err != nil {
				return jobs.Permanent(err)
			}
			return s.runScan(ctx, pl.LibraryID, p.Set)
		},
	})
	r.Register(KindScanAll, jobs.KindConfig{
		Handler: func(ctx context.Context, _ *domain.Job, _ *jobs.Progress) error {
			libs, err := s.Store.Libraries().List(ctx)
			if err != nil {
				return err
			}
			for _, l := range libs {
				if _, err := s.Scan(ctx, l.ID); err != nil {
					return err
				}
			}
			return nil
		},
	})
	sch.Register(jobs.TaskDef{
		Key: TaskScanAll, Kind: KindScanAll, Interval: ScanInterval, Enabled: true,
		Description: "Scan every library for new, changed and missing files",
	})
}

func (s *Service) runScan(ctx context.Context, libraryID string, progress func(float64)) error {
	lib, err := s.Store.Libraries().Get(ctx, libraryID)
	if errors.Is(err, db.ErrNotFound) {
		return jobs.Permanent(err) // deleted since it was queued
	}
	if err != nil {
		return err
	}
	started := time.Now()
	res, err := s.Scanner.Scan(ctx, libraryID, progress)
	if err != nil {
		return err
	}
	res.Started = started
	s.Log.Info("library scanned", "library", lib.Name, "found", res.Found, "added", res.Added,
		"changed", res.Changed, "moved", res.Moved, "missing", res.Missing, "restored", res.Restored,
		"probed", res.Probed, "probe_errors", res.ProbeErrors, "unparsed", len(res.Unparsed),
		"ms", time.Since(started).Milliseconds())
	if res.Changes() || len(res.SkippedRoot) > 0 {
		severity := "info"
		msg := fmt.Sprintf("Scanned %s: %d added, %d changed, %d moved, %d missing, %d back",
			lib.Name, res.Added, res.Changed, res.Moved, res.Missing, res.Restored)
		if len(res.SkippedRoot) > 0 {
			severity = "warn"
			msg += fmt.Sprintf("; %d folder(s) unreachable and left untouched", len(res.SkippedRoot))
		}
		s.Activity.Add(ctx, "", severity, "library.scanned", msg, map[string]any{"library": lib.ID, "result": res})
	}
	if s.Bus != nil {
		// The scan's details (paths, unparsed file names) are for admins;
		// everyone who can see the library just learns it changed.
		s.Bus.Publish(events.Event{Type: "library.scanned", Data: map[string]any{"libraryId": lib.ID, "result": res}, AdminOnly: true})
		s.Bus.Publish(events.Event{Type: "library.updated", Data: map[string]any{"libraryId": lib.ID}, LibraryID: lib.ID})
	}
	if s.AfterScan != nil {
		s.AfterScan(ctx, lib.ID, res)
	}
	return nil
}

// Scan queues a scan; an already queued or running scan is returned instead.
func (s *Service) Scan(ctx context.Context, libraryID string) (*domain.Job, error) {
	j, _, err := s.Runner.Enqueue(ctx, KindScan, ScanPayload{LibraryID: libraryID},
		jobs.Options{DedupeKey: "scan:" + libraryID, MaxAttempts: 2})
	return j, err
}

// CleanPaths validates folders: absolute, existing, readable directories that
// do not overlap with each other or with another library's folders.
func (s *Service) CleanPaths(ctx context.Context, selfID string, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, invalid("add at least one folder")
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if !filepath.IsAbs(p) {
			return nil, invalid("%q is not an absolute path", p)
		}
		p = filepath.Clean(p)
		st, err := os.Stat(p)
		if err != nil {
			return nil, invalid("%s cannot be opened: %v", p, err)
		}
		if !st.IsDir() {
			return nil, invalid("%s is not a folder", p)
		}
		if _, err := os.ReadDir(p); err != nil {
			return nil, invalid("%s cannot be read: %v", p, err)
		}
		out = append(out, p)
	}
	all, err := s.Store.Libraries().AllPaths(ctx)
	if err != nil {
		return nil, err
	}
	for i, p := range out {
		for _, q := range out[i+1:] {
			if overlaps(p, q) {
				return nil, invalid("%s and %s overlap", p, q)
			}
		}
		for _, other := range all {
			if other.LibraryID != selfID && overlaps(p, other.Path) {
				return nil, invalid("%s overlaps a folder of another library (%s)", p, other.Path)
			}
		}
	}
	return out, nil
}

func overlaps(a, b string) bool { return a == b || under(a, []string{b}) || under(b, []string{a}) }

func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 100 {
		return "", invalid("the name must be 1 to 100 characters")
	}
	return name, nil
}

// Create adds a library and queues its first scan.
func (s *Service) Create(ctx context.Context, name string, kind domain.LibraryKind, paths []string, by *domain.User) (*domain.Library, error) {
	name, err := cleanName(name)
	if err != nil {
		return nil, err
	}
	if !kind.Valid() {
		return nil, invalid("the type must be movie, show, anime, documentary, music, book or photo")
	}
	clean, err := s.CleanPaths(ctx, "", paths)
	if err != nil {
		return nil, err
	}
	now := db.Now()
	l := &domain.Library{ID: db.NewID(), Name: name, Kind: kind, CreatedAt: now, UpdatedAt: now, Paths: clean}
	if err := s.Store.InTx(ctx, func(r db.Repos) error { return r.Libraries().Insert(ctx, l) }); err != nil {
		return nil, err
	}
	s.Activity.Add(ctx, by.ID, "info", "library.created",
		fmt.Sprintf("%s added the library %s (%s)", by.Username, name, strings.Join(clean, ", ")), map[string]any{"library": l.ID})
	s.pathsChanged()
	if _, err := s.Scan(ctx, l.ID); err != nil {
		s.Log.Error("queue first scan", "err", err)
	}
	return s.Store.Libraries().Get(ctx, l.ID)
}

// Update renames a library and/or replaces its folders (nil keeps them).
func (s *Service) Update(ctx context.Context, id string, name *string, paths []string, by *domain.User) (*domain.Library, error) {
	l, err := s.Store.Libraries().Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if name != nil {
		if l.Name, err = cleanName(*name); err != nil {
			return nil, err
		}
	}
	var clean []string
	if paths != nil {
		if clean, err = s.CleanPaths(ctx, id, paths); err != nil {
			return nil, err
		}
	}
	l.UpdatedAt = db.Now()
	err = s.Store.InTx(ctx, func(r db.Repos) error {
		if err := r.Libraries().Update(ctx, l); err != nil {
			return err
		}
		if clean != nil {
			return r.Libraries().SetPaths(ctx, id, clean)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.Activity.Add(ctx, by.ID, "info", "library.updated", by.Username+" changed the library "+l.Name, map[string]any{"library": id})
	if clean != nil {
		s.pathsChanged()
		if _, err := s.Scan(ctx, id); err != nil {
			s.Log.Error("queue scan", "err", err)
		}
	}
	return s.Store.Libraries().Get(ctx, id)
}

// Delete removes a library from the catalogue. Files on disk are not touched,
// but the library's watch history goes with it.
func (s *Service) Delete(ctx context.Context, id string, by *domain.User) error {
	l, err := s.Store.Libraries().Get(ctx, id)
	if err != nil {
		return err
	}
	if err := s.Store.Libraries().Delete(ctx, id); err != nil {
		return err
	}
	s.Activity.Add(ctx, by.ID, "warn", "library.deleted",
		by.Username+" removed the library "+l.Name+" (files on disk were not touched)", map[string]any{"library": id})
	s.pathsChanged()
	if s.Bus != nil {
		s.Bus.Publish(events.Event{Type: "library.updated", Data: map[string]any{"libraryId": id, "deleted": true}})
	}
	return nil
}

// RemoveMissing forgets files that are missing, and items left with no files.
// This is the only way catalogue entries are removed, and only on request.
func (s *Service) RemoveMissing(ctx context.Context, id string, by *domain.User) (int64, error) {
	l, err := s.Store.Libraries().Get(ctx, id)
	if err != nil {
		return 0, err
	}
	var items int64
	err = s.Store.InTx(ctx, func(r db.Repos) error {
		if err := r.Items().RefreshAvailability(ctx, id); err != nil {
			return err
		}
		var err error
		if items, err = r.Items().DeleteUnavailable(ctx, id); err != nil {
			return err
		}
		if _, err := r.Media().DeleteMissingFiles(ctx, id); err != nil {
			return err
		}
		_, err = r.Media().DeleteEmptyVersions(ctx, id)
		return err
	})
	if err != nil {
		return 0, err
	}
	s.Activity.Add(ctx, by.ID, "warn", "library.cleaned",
		fmt.Sprintf("%s removed missing files from %s (%d items)", by.Username, l.Name, items), map[string]any{"library": id})
	if s.Bus != nil {
		s.Bus.Publish(events.Event{Type: "library.updated", Data: map[string]any{"libraryId": id}, LibraryID: id})
	}
	return items, nil
}

func (s *Service) pathsChanged() {
	if s.PathsChanged != nil {
		s.PathsChanged()
	}
}
