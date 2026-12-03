package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/events"
	"muncher/internal/jobs"
	"muncher/internal/library/naming"
)

// Job kinds and the scheduled task this package owns.
const (
	KindRefreshItem    = "metadata.refresh_item"
	KindRefreshLibrary = "metadata.refresh_library"
	KindRefreshStale   = "metadata.refresh_stale"
	TaskRefreshStale   = "metadata.refresh_stale"

	// StaleAfter is when matched metadata is fetched again (ratings change,
	// new seasons appear).
	StaleAfter = 30 * 24 * time.Hour
)

// ItemPayload is the payload of an item refresh.
type ItemPayload struct {
	ItemID    string `json:"itemId"`
	MatchTMDb string `json:"matchTmdb,omitempty"`
	Unmatch   bool   `json:"unmatch,omitempty"`
}

// LibraryPayload is the payload of a library refresh. All refreshes every
// title; otherwise only titles never refreshed or older than StaleAfter.
type LibraryPayload struct {
	LibraryID string `json:"libraryId"`
	All       bool   `json:"all,omitempty"`
	NewOnly   bool   `json:"newOnly,omitempty"` // only titles never refreshed
	// NotifySince, after a scan: titles added from then on are announced
	// once their metadata (and so their age rating) is known.
	NotifySince *time.Time `json:"notifySince,omitempty"`
}

// Register adds the metadata job kinds and the periodic refresh.
func (r *Refresher) Register(run *jobs.Runner, sch *jobs.Scheduler) {
	run.Register(KindRefreshItem, jobs.KindConfig{
		Concurrency: 2,
		Timeout:     10 * time.Minute,
		Handler: func(ctx context.Context, j *domain.Job, _ *jobs.Progress) error {
			var p ItemPayload
			if err := json.Unmarshal([]byte(j.Payload), &p); err != nil {
				return jobs.Permanent(err)
			}
			// One title refreshed on request: fetch everything anew.
			err := r.RefreshItem(Fresh(ctx), p.ItemID, Options{MatchTMDb: p.MatchTMDb, Unmatch: p.Unmatch})
			if errors.Is(err, db.ErrNotFound) {
				return jobs.Permanent(err)
			}
			if errors.Is(err, ErrTMDbAuth) {
				return jobs.Permanent(err)
			}
			return err
		},
	})
	run.Register(KindRefreshLibrary, jobs.KindConfig{
		Concurrency: 1,
		Timeout:     12 * time.Hour,
		Handler: func(ctx context.Context, j *domain.Job, p *jobs.Progress) error {
			var pl LibraryPayload
			if err := json.Unmarshal([]byte(j.Payload), &pl); err != nil {
				return jobs.Permanent(err)
			}
			return r.RefreshLibrary(ctx, pl, p.Set)
		},
	})
	run.Register(KindRefreshStale, jobs.KindConfig{
		Handler: func(ctx context.Context, _ *domain.Job, _ *jobs.Progress) error {
			libs, err := r.Store.Libraries().List(ctx)
			if err != nil {
				return err
			}
			for _, l := range libs {
				if _, err := QueueLibrary(ctx, run, LibraryPayload{LibraryID: l.ID}); err != nil {
					return err
				}
			}
			return nil
		},
	})
	sch.Register(jobs.TaskDef{
		Key: TaskRefreshStale, Kind: KindRefreshStale, Interval: 7 * 24 * time.Hour, Enabled: true,
		Description: "Fetch metadata again for titles last updated more than 30 days ago",
	})
}

// QueueLibrary queues a library refresh (an existing queued one is reused).
func QueueLibrary(ctx context.Context, run *jobs.Runner, p LibraryPayload) (*domain.Job, error) {
	key := "meta-lib:" + p.LibraryID
	if p.NotifySince != nil {
		key += ":notify" // not folded into a queued refresh that would not announce
	}
	j, _, err := run.Enqueue(ctx, KindRefreshLibrary, p, jobs.Options{DedupeKey: key, MaxAttempts: 2})
	return j, err
}

// QueueItem queues one item's refresh.
func QueueItem(ctx context.Context, run *jobs.Runner, p ItemPayload) (*domain.Job, error) {
	j, _, err := run.Enqueue(ctx, KindRefreshItem, p, jobs.Options{DedupeKey: "meta-item:" + p.ItemID, Priority: 5, MaxAttempts: 3})
	return j, err
}

// RefreshLibrary refreshes the titles of a library that need it. A failure
// on one title is logged and the run carries on; that title is retried on
// the next run.
func (r *Refresher) RefreshLibrary(ctx context.Context, p LibraryPayload, progress func(float64)) error {
	if progress == nil {
		progress = func(float64) {}
	}
	before := db.Now().Add(-StaleAfter)
	switch {
	case p.All:
		before = db.Now().Add(time.Minute)
		ctx = Fresh(ctx)
	case p.NewOnly:
		before = time.UnixMilli(1).UTC()
	}
	tried := map[string]bool{}
	done, failed := 0, 0
	for {
		ids, err := r.Store.Metadata().ItemsNeedingRefresh(ctx, p.LibraryID, before, 100)
		if err != nil {
			return err
		}
		var todo []string
		for _, id := range ids {
			if !tried[id] {
				todo = append(todo, id)
			}
		}
		if len(todo) == 0 {
			break
		}
		for _, id := range todo {
			if err := ctx.Err(); err != nil {
				return err
			}
			tried[id] = true
			if err := r.RefreshItem(ctx, id, Options{}); err != nil {
				if errors.Is(err, db.ErrNotFound) {
					continue // merged into a duplicate or deleted meanwhile
				}
				if errors.Is(err, ErrTMDbAuth) {
					return jobs.Permanent(err) // every title would fail the same way
				}
				failed++
				r.Log.Warn("metadata refresh failed", "item", id, "err", err)
			}
			done++
			progress(float64(done) / float64(done+len(ids)-len(todo)+1))
		}
	}
	if _, err := r.Store.Metadata().DeleteOrphanPeople(ctx); err != nil {
		r.Log.Warn("cleaning up people", "err", err)
	}
	r.translateGenres(ctx)
	if r.Bus != nil {
		r.Bus.Publish(events.Event{Type: "library.updated", Data: map[string]any{"libraryId": p.LibraryID}, LibraryID: p.LibraryID})
	}
	if p.NotifySince != nil && r.Announce != nil {
		r.Announce(ctx, p.LibraryID, *p.NotifySince)
	}
	r.Log.Info("library metadata refreshed", "library", p.LibraryID, "titles", done, "failed", failed)
	return nil
}

// BackfillSearchText gives items created before search existed their search
// text. It runs once at startup and is cheap when there is nothing to do.
func BackfillSearchText(ctx context.Context, store db.Store) (int, error) {
	n := 0
	for {
		items, err := store.Metadata().ItemsMissingSearchText(ctx, 500)
		if err != nil {
			return n, err
		}
		progressed := false
		for _, it := range items {
			text := naming.SearchText(it.Title, it.OriginalTitle)
			if text == "" {
				text = " " // nothing searchable; mark as done
			}
			if err := store.Metadata().SetSearchText(ctx, it.ID, text); err != nil {
				return n, err
			}
			n++
			progressed = true
		}
		if !progressed || len(items) < 500 {
			return n, nil
		}
	}
}
