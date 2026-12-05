package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/smartpl"
)

// Smart playlists: a playlist with rules instead of entries. The rules run
// when the playlist is read, for its owner, so it follows the library and the
// person's own play data. Editing is by rules only; entries cannot be added,
// removed or moved, and the Jellyfin-compatible API shows them read-only.

// smartError answers a rule the person can fix with 422, and anything else
// with 500. It reports whether err was set.
func (s *server) smartError(w http.ResponseWriter, what string, err error) bool {
	if err == nil {
		return false
	}
	var se *smartpl.Error
	if errors.As(err, &se) {
		writeError(w, http.StatusUnprocessableEntity, "invalid_rules", se.Msg)
		return true
	}
	s.internalError(w, what, err)
	return true
}

// runSmart runs a smart playlist's rules once and keeps the answer on p,
// with its count and length. A manual playlist is left alone.
func (s *server) runSmart(ctx context.Context, p *domain.Playlist) error {
	if p.Rules == nil || p.Picked != nil {
		return nil
	}
	hits, err := s.Store.Playlists().Smart(ctx, p.UserID, *p.Rules, db.Now())
	var se *smartpl.Error
	if errors.As(err, &se) {
		// Rules that no longer pass: no songs, and the rules stay to be fixed.
		p.InvalidRules, p.Picked, p.Count, p.DurationMs = true, []domain.SmartHit{}, 0, 0
		return nil
	}
	if err != nil {
		return err
	}
	p.Picked, p.Count, p.DurationMs = hits, int64(len(hits)), 0
	for _, h := range hits {
		p.DurationMs += h.RuntimeMs
	}
	return nil
}

// entriesOf lists the songs of a playlist in order. A smart playlist's
// entries are made up for the occasion: their id is the song's and they
// cannot be changed.
func (s *server) entriesOf(ctx context.Context, p *domain.Playlist) ([]*domain.PlaylistEntry, error) {
	if p.Rules == nil {
		return s.Store.Playlists().Entries(ctx, p.ID)
	}
	if err := s.runSmart(ctx, p); err != nil {
		return nil, err
	}
	out := make([]*domain.PlaylistEntry, len(p.Picked))
	for i, h := range p.Picked {
		out[i] = &domain.PlaylistEntry{ID: h.ID, PlaylistID: p.ID, ItemID: h.ID, Position: i, AddedAt: p.UpdatedAt}
	}
	return out, nil
}

// manualOnly is true for a playlist of the person's own picking. For a smart
// one, whose songs come from rules, it answers 409 and is false.
func manualOnly(w http.ResponseWriter, p *domain.Playlist) bool {
	if p.Rules == nil {
		return true
	}
	writeError(w, http.StatusConflict, "smart_playlist", "a smart playlist is made of rules; change its rules instead")
	return false
}

// previewSmart answers POST /playlists/preview: what rules would pick right
// now, without saving anything.
func (s *server) previewSmart(w http.ResponseWriter, r *http.Request) {
	var req domain.SmartRules
	if !decodeJSON(w, r, &req) {
		return
	}
	canon, _, err := smartpl.Compile(req)
	if s.smartError(w, "preview smart playlist", err) {
		return
	}
	user := principal(r).User.ID
	if !allowPreview(user, time.Now()) {
		w.Header().Set("Retry-After", "2")
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many previews; wait a moment")
		return
	}
	p := &domain.Playlist{UserID: user, Rules: &canon}
	if s.smartError(w, "preview smart playlist", s.runSmart(r.Context(), p)) {
		return
	}
	out := playlistJSON{Name: "", Count: p.Count, DurationMs: p.DurationMs, PosterIDs: []string{}, Smart: &canon}
	ids := make([]string, 0, 10)
	for _, h := range p.Picked[:min(len(p.Picked), 10)] {
		ids = append(ids, h.ID)
	}
	tracks, err := s.trackList(r.Context(), user, ids)
	if err != nil {
		s.internalError(w, "preview smart playlist", err)
		return
	}
	out.Tracks = &tracks
	writeJSON(w, http.StatusOK, out)
}

// maxSmartPerRequest is how many smart playlists one request may add songs from.
const maxSmartPerRequest = 3

var errTooManySmart = errors.New("add songs from at most 3 smart playlists at a time")
