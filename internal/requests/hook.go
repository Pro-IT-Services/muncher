package requests

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"muncher/internal/domain"
)

// arrEvent is the part of a Radarr or Sonarr webhook ("Connect" →
// "Webhook") that tells which files changed.
type arrEvent struct {
	EventType string `json:"eventType"`
	Movie     *struct {
		FolderPath string `json:"folderPath"`
	} `json:"movie"`
	MovieFile *struct {
		Path string `json:"path"`
	} `json:"movieFile"`
	Series *struct {
		Path string `json:"path"`
	} `json:"series"`
	EpisodeFile *struct {
		Path string `json:"path"`
	} `json:"episodeFile"`
}

// HookResult says what an import notice led to.
type HookResult struct {
	Event   string   `json:"event"`
	Scanned []string `json:"scanned"` // library ids
}

// HandleArrHook scans the library a Radarr or Sonarr import landed in. When
// no library folder contains the reported path (Radarr may see the files
// under another path, as in Docker), every library of the matching kind is
// scanned.
func (s *Service) HandleArrHook(ctx context.Context, body []byte) (*HookResult, error) {
	var e arrEvent
	if err := json.Unmarshal(body, &e); err != nil {
		return nil, fmt.Errorf("%w: not a Radarr or Sonarr webhook", ErrBadInput)
	}
	res := &HookResult{Event: e.EventType, Scanned: []string{}}
	switch e.EventType {
	case "Download", "Rename", "MovieFileDelete", "EpisodeFileDelete", "MovieDelete", "SeriesDelete":
	default:
		return res, nil // Test, Grab, Health …: nothing to do
	}
	var paths []string
	kind := domain.LibraryMovies
	switch {
	case e.Movie != nil || e.MovieFile != nil:
		if e.MovieFile != nil {
			paths = append(paths, e.MovieFile.Path)
		}
		if e.Movie != nil {
			paths = append(paths, e.Movie.FolderPath)
		}
	case e.Series != nil || e.EpisodeFile != nil:
		kind = domain.LibraryShows
		if e.EpisodeFile != nil {
			paths = append(paths, e.EpisodeFile.Path)
		}
		if e.Series != nil {
			paths = append(paths, e.Series.Path)
		}
	default:
		return res, nil
	}
	libs, err := s.Store.Libraries().List(ctx)
	if err != nil {
		return nil, err
	}
	scan := map[string]bool{}
	for _, l := range libs {
		for _, root := range l.Paths {
			for _, p := range paths {
				if p != "" && within(root, p) {
					scan[l.ID] = true
				}
			}
		}
	}
	if len(scan) == 0 {
		for _, l := range libs {
			if l.Kind == kind {
				scan[l.ID] = true
			}
		}
	}
	for id := range scan {
		if s.Rescan != nil {
			s.Rescan(ctx, id)
		}
		res.Scanned = append(res.Scanned, id)
	}
	s.Log.Info("Radarr or Sonarr reported a change", "event", e.EventType, "libraries", len(res.Scanned))
	return res, nil
}

// within reports whether p is root or below it (paths as the other program
// reports them, so both separators are accepted).
func within(root, p string) bool {
	norm := func(s string) string {
		return strings.TrimSuffix(filepath.ToSlash(filepath.Clean(strings.ReplaceAll(s, `\`, "/"))), "/")
	}
	r, q := norm(root), norm(p)
	return q == r || strings.HasPrefix(q, r+"/")
}
