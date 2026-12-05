package api

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"

	"muncher/internal/domain"
)

// Limits that keep smart playlists cheap: each one runs a query whenever it
// is listed or opened, so a person has few of them, previews are rate
// limited, and one request takes songs from only a few.

// roomForPlaylist refuses a new playlist past the per-person caps.
func (s *server) roomForPlaylist(w http.ResponseWriter, ctx context.Context, user string, smart bool) bool {
	list, err := s.Store.Playlists().ListByUser(ctx, user)
	if err != nil {
		s.internalError(w, "count playlists", err)
		return false
	}
	smarts := 0
	for _, p := range list {
		if p.Rules != nil {
			smarts++
		}
	}
	switch {
	case len(list) >= domain.MaxPlaylists:
		writeError(w, http.StatusUnprocessableEntity, "too_many", "you can keep up to "+strconv.Itoa(domain.MaxPlaylists)+" playlists")
	case smart && smarts >= domain.MaxSmartPlaylists:
		writeError(w, http.StatusUnprocessableEntity, "too_many", "you can keep up to "+strconv.Itoa(domain.MaxSmartPlaylists)+" smart playlists")
	default:
		return true
	}
	return false
}

func (s *jfServer) roomForJFPlaylist(w http.ResponseWriter, r *http.Request) bool {
	list, err := s.Store.Playlists().ListByUser(r.Context(), s.user(r).ID)
	if err != nil {
		jfError(w, http.StatusInternalServerError, "Error")
		return false
	}
	if len(list) >= domain.MaxPlaylists {
		jfError(w, http.StatusBadRequest, "Too many playlists")
		return false
	}
	return true
}

// previewBucket limits how often one person may run previews: a burst of 30,
// then one a second.
var previewBucket = struct {
	sync.Mutex
	m map[string]*bucket
}{m: map[string]*bucket{}}

type bucket struct {
	tokens float64
	at     time.Time
}

func allowPreview(user string, now time.Time) bool {
	previewBucket.Lock()
	defer previewBucket.Unlock()
	if len(previewBucket.m) > 1000 {
		for k, b := range previewBucket.m {
			if now.Sub(b.at) > time.Minute {
				delete(previewBucket.m, k)
			}
		}
	}
	b := previewBucket.m[user]
	if b == nil {
		b = &bucket{tokens: 30, at: now}
		previewBucket.m[user] = b
	}
	b.tokens = min(30, b.tokens+now.Sub(b.at).Seconds())
	b.at = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
