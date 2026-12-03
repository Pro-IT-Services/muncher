package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/metadata"
)

// Watch order of an anime: its series, films, OVAs and specials in the
// order they came out (AniList's prequels and sequels), each linked to the
// title in the library when it is there.

type watchEntryJSON struct {
	metadata.WatchEntry
	ItemID       string `json:"itemId,omitempty"`   // the film, or the series a season belongs to
	SeasonID     string `json:"seasonId,omitempty"` // the season, for series
	SeasonNumber int    `json:"seasonNumber,omitempty"`
	Current      bool   `json:"current"` // the title asked about
}

// watchOrder answers GET /api/v1/items/{id}/watch-order for a series,
// season or film of an anime library.
func (s *server) watchOrder(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	it, err := s.Store.Items().Get(ctx, r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "watch order", err)
		return
	}
	season := 0
	if it.Kind == domain.ItemSeason {
		if it.IndexNumber != nil {
			season = *it.IndexNumber
		}
		if it, err = s.Store.Items().Get(ctx, it.ParentID); err != nil {
			s.libraryError(w, "watch order", err)
			return
		}
		// The route checked the season; its show is checked too.
		if ok, err := s.itemVisible(ctx, r, it.ID); err != nil || !ok {
			notVisible(w)
			return
		}
	}
	showList := s.watchOrderListFor(r)
	none := map[string]any{"entries": []watchEntryJSON{}, "shelf": []cardJSON{}, "showList": showList}
	lib, err := s.Store.Libraries().Get(ctx, it.LibraryID)
	if err != nil {
		s.libraryError(w, "watch order", err)
		return
	}
	if lib.Kind != domain.LibraryAnime || (it.Kind != domain.ItemShow && it.Kind != domain.ItemMovie) || s.Metadata == nil {
		writeJSON(w, http.StatusOK, none)
		return
	}
	ids, err := s.Store.Metadata().ExternalIDs(ctx, it.ID)
	if err != nil {
		s.internalError(w, "watch order", err)
		return
	}
	alID, _ := strconv.Atoi(ids[metadata.ProviderAniList])
	if alID == 0 {
		writeJSON(w, http.StatusOK, none)
		return
	}
	entries, err := s.Metadata.AnimeWatchOrder(ctx, alID, metadata.AnimeTitlesOf(lib))
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		s.Log.Warn("watch order from AniList", "item", it.ID, "err", err)
		writeError(w, http.StatusBadGateway, "provider_unavailable", "AniList could not be reached; try again later")
		return
	}
	out := s.linkWatchOrder(ctx, r, lib.ID, entries)
	for i := range out {
		e := &out[i]
		e.Current = e.ItemID == it.ID && (it.Kind == domain.ItemMovie || season == 0 || e.SeasonNumber == season)
	}
	shelf := []cardJSON{}
	if it.Kind == domain.ItemShow {
		shelf = s.watchOrderShelf(ctx, r, out)
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": out, "shelf": shelf, "showList": showList})
}

// watchOrderListFor is whether the caller sees the whole watch order: their
// own choice, else the server's default.
func (s *server) watchOrderListFor(r *http.Request) bool {
	var p struct {
		WatchOrderList *bool `json:"watchOrderList"`
	}
	_ = json.Unmarshal([]byte(principal(r).User.Prefs), &p)
	if p.WatchOrderList != nil {
		return *p.WatchOrderList
	}
	return s.loadFeatures(r.Context()).WatchOrderList
}

// watchOrderShelf is a series page's seasons row in watch order: the
// seasons and films of the franchise that are in the library.
func (s *server) watchOrderShelf(ctx context.Context, r *http.Request, entries []watchEntryJSON) []cardJSON {
	var ids []string
	seen := map[string]bool{}
	for _, e := range entries {
		id := e.SeasonID
		if id == "" {
			id = e.ItemID
		}
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return []cardJSON{}
	}
	u := principal(r).User
	cards, err := s.Store.Items().Cards(ctx, u.ID, ids)
	if err != nil {
		s.Log.Warn("watch order cards", "err", err)
		return []cardJSON{}
	}
	byID := map[string]cardJSON{}
	for _, c := range s.cards(ctx, u, cards) {
		byID[c.ID] = c
	}
	out := []cardJSON{}
	for _, id := range ids {
		if c, ok := byID[id]; ok {
			out = append(out, c)
		}
	}
	return out
}

// linkWatchOrder finds the titles of a watch order in the library that the
// viewer may see: films by their AniList id, and series seasons by
// following each series' seasons from its own entry.
func (s *server) linkWatchOrder(ctx context.Context, r *http.Request, libraryID string, entries []metadata.WatchEntry) []watchEntryJSON {
	visible := func(id string) bool {
		ok, err := s.itemVisible(ctx, r, id)
		return err == nil && ok
	}
	type place struct {
		show, season string
		number       int
	}
	seasons := map[int]place{} // AniList id → season in the library
	for _, e := range entries {
		if _, done := seasons[e.AniListID]; done || e.Format == "MOVIE" {
			continue
		}
		showID, err := s.Store.Metadata().FindByExternalID(ctx, libraryID, domain.ItemShow, metadata.ProviderAniList, strconv.Itoa(e.AniListID), "")
		if err != nil || !visible(showID) {
			continue
		}
		children, err := s.Store.Metadata().Children(ctx, showID)
		if err != nil {
			continue
		}
		byNumber, last := map[int]string{}, 0
		for _, c := range children {
			if c.Kind == domain.ItemSeason && c.IndexNumber != nil && *c.IndexNumber > 0 {
				byNumber[*c.IndexNumber] = c.ID
				last = max(last, *c.IndexNumber)
			}
		}
		for id, n := range s.Metadata.AnimeSeasons(ctx, e.AniListID, max(1, last)) {
			if _, taken := seasons[id]; !taken {
				seasons[id] = place{show: showID, season: byNumber[n], number: n}
			}
		}
	}
	out := make([]watchEntryJSON, 0, len(entries))
	for _, e := range entries {
		j := watchEntryJSON{WatchEntry: e}
		if p, ok := seasons[e.AniListID]; ok && p.season != "" {
			j.ItemID, j.SeasonID, j.SeasonNumber = p.show, p.season, p.number
		} else if e.Format != "TV" && e.Format != "TV_SHORT" {
			id, err := s.Store.Metadata().FindByExternalID(ctx, libraryID, domain.ItemMovie, metadata.ProviderAniList, strconv.Itoa(e.AniListID), "")
			if err == nil && visible(id) {
				j.ItemID = id
			} else if err != nil && !errors.Is(err, db.ErrNotFound) {
				s.Log.Warn("watch order: finding a film", "err", err)
			}
		}
		out = append(out, j)
	}
	return out
}
