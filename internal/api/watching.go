package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/metadata"
	"muncher/internal/requests"
)

// Home and watching: Next Up beside Continue Watching, hiding titles from
// both, the watchlist, thumbs, hidden spoilers and missing episodes. Every
// route acts only on the signed-in person; routes that name an item are
// wrapped in itemScoped, so items a person may not see answer 404.

const (
	// nextUpWithin is how long ago a person may have last watched a show for
	// it to appear in Next Up.
	nextUpWithin = 6 * 30 * 24 * time.Hour
	// homeRowSize is how many cards Continue Watching holds.
	homeRowSize = 20
	// maxWatchlist caps one person's list.
	maxWatchlist = 1000
)

// ── per-person settings ──────────────────────────────────────────────────

// watchPrefs are the viewer's two switches for show pages, both off by
// default. They live in the prefs object next to the playback preferences.
type watchPrefs struct {
	HideSpoilers        bool `json:"hideSpoilers"`
	ShowMissingEpisodes bool `json:"showMissingEpisodes"`
}

func watchPrefsOf(u *domain.User) watchPrefs {
	var p watchPrefs
	if u != nil && u.Prefs != "" {
		_ = json.Unmarshal([]byte(u.Prefs), &p)
	}
	return p
}

// hideSpoiler reports whether an episode's title, story and still are to be
// held back from this viewer: the setting is on and they have not watched it.
func hideSpoiler(p watchPrefs, kind domain.ItemKind, played bool) bool {
	return p.HideSpoilers && kind == domain.ItemEpisode && !played
}

// redactCard holds back what an unwatched episode would give away: its
// title (only the number stays) and, through Spoiler, its still.
func redactCard(c *cardJSON) {
	c.Spoiler = true
	c.BackdropID = "" // an episode's still: not sent at all
	c.Title = ""
	if c.IndexNumber != nil {
		c.Title = fmt.Sprintf("Episode %d", *c.IndexNumber)
	}
}

// ── Continue Watching with Next Up ───────────────────────────────────────

// continueRow merges started titles and Next Up, newest activity first. A
// show's next episode is left out when that episode is already in progress.
func (s *server) continueRow(ctx context.Context, u *domain.User) ([]cardJSON, error) {
	started, err := s.Store.Items().ContinueWatching(ctx, u.ID, homeRowSize)
	if err != nil {
		return nil, err
	}
	next, err := s.Store.Items().NextUp(ctx, u.ID, db.Now().Add(-nextUpWithin), homeRowSize)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, c := range started {
		have[c.ID] = true
	}
	type entry struct {
		card   *domain.ItemCard
		nextUp bool
	}
	var all []entry
	for _, c := range started {
		all = append(all, entry{c, false})
	}
	for _, c := range next {
		if !have[c.ID] {
			all = append(all, entry{c, true})
		}
	}
	at := func(c *domain.ItemCard) time.Time {
		if c.LastPlayedAt != nil {
			return *c.LastPlayedAt
		}
		return time.Time{}
	}
	sort.SliceStable(all, func(i, j int) bool { return at(all[i].card).After(at(all[j].card)) })
	if len(all) > homeRowSize {
		all = all[:homeRowSize]
	}
	cards := make([]*domain.ItemCard, len(all))
	for i, e := range all {
		cards[i] = e.card
	}
	out := s.cards(ctx, u, cards)
	for i, e := range all {
		out[i].NextUp = e.nextUp
	}
	return out, nil
}

// hideTarget is the movie or show a card or page stands for when hiding:
// episodes and seasons stand for their show.
func hideTarget(it *domain.Item) (string, bool) {
	switch it.Kind {
	case domain.ItemMovie, domain.ItemShow:
		return it.ID, true
	case domain.ItemEpisode, domain.ItemSeason:
		return it.ShowID, it.ShowID != ""
	}
	return "", false
}

// setContinueHidden hides a title from the signed-in person's Continue
// Watching and Next Up, or shows it again. Progress is kept; playing the
// title again shows it too.
func (s *server) setContinueHidden(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Hidden bool `json:"hidden"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	it, err := s.Store.Items().Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "hide from continue watching", err)
		return
	}
	target, ok := hideTarget(it)
	if !ok {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "only movies and shows can be hidden from Continue Watching")
		return
	}
	if err := s.Store.UserData().SetHidden(r.Context(), principal(r).User.ID, target, req.Hidden, db.Now()); err != nil {
		s.libraryError(w, "hide from continue watching", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"hidden": req.Hidden, "itemId": target})
}

// ── thumbs ───────────────────────────────────────────────────────────────

func ratable(k domain.ItemKind) bool {
	return k == domain.ItemMovie || k == domain.ItemShow || k == domain.ItemEpisode || k == domain.ItemTrack
}

// setRating stores the signed-in person's thumbs on a title: 1 up, -1 down,
// 0 to take it back.
func (s *server) setRating(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Rating int `json:"rating"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Rating < -1 || req.Rating > 1 {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "rating is -1, 0 or 1")
		return
	}
	it, err := s.Store.Items().Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "rating", err)
		return
	}
	if !ratable(it.Kind) {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "only movies, shows, episodes and songs can be rated")
		return
	}
	if err := s.Recommend.SetRating(r.Context(), principal(r).User.ID, it.ID, req.Rating); err != nil {
		s.internalError(w, "rating", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rating": req.Rating})
}

// ── watchlist ────────────────────────────────────────────────────────────

type watchlistEntryJSON struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	// ItemID and Card: the title is in a library the person can see.
	ItemID string    `json:"itemId,omitempty"`
	Card   *cardJSON `json:"card,omitempty"`
	// TmdbID, Year and PosterURL: a Discover title; it can be requested.
	TmdbID    int       `json:"tmdbId,omitempty"`
	Year      int       `json:"year,omitempty"`
	PosterURL string    `json:"posterUrl,omitempty"`
	AddedAt   time.Time `json:"addedAt"`
	// Arrived: it was waiting for the library and has come.
	Arrived bool `json:"arrived,omitempty"`
}

// myWatchlist lists the signed-in person's watchlist: library titles as
// cards, titles still waiting for the library as Discover entries.
func (s *server) myWatchlist(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), principal(r).User
	// Titles that arrived since the last scan announcement are linked now.
	if s.Notify != nil {
		if err := s.Notify.WatchlistArrivals(ctx, u.ID); err != nil {
			s.Log.Warn("watchlist arrivals", "err", err)
		}
	}
	entries, err := s.Store.Watchlist().List(ctx, u.ID)
	if err != nil {
		s.internalError(w, "watchlist", err)
		return
	}
	var itemIDs []string
	for _, e := range entries {
		if e.ItemID != "" {
			itemIDs = append(itemIDs, e.ItemID)
		}
	}
	cards, err := s.Store.Items().Cards(ctx, u.ID, itemIDs)
	if err != nil {
		s.internalError(w, "watchlist cards", err)
		return
	}
	byID := map[string]cardJSON{}
	for _, c := range s.cards(ctx, u, cards) {
		byID[c.ID] = c
	}
	out := []watchlistEntryJSON{}
	for _, e := range entries {
		j := watchlistEntryJSON{ID: e.ID, Kind: string(e.Kind), Title: e.Title, AddedAt: e.AddedAt, Arrived: e.LinkedAt != nil}
		if c, ok := byID[e.ItemID]; ok && e.ItemID != "" {
			j.ItemID, j.Card, j.Title = e.ItemID, &c, c.Title
			if e.TmdbID > 0 {
				j.TmdbID = e.TmdbID
			}
		} else if e.TmdbID > 0 {
			// Waiting for the library, or the title is no longer one this
			// person can see: it stays a Discover entry.
			j.TmdbID, j.Year, j.PosterURL, j.Arrived = e.TmdbID, e.Year, e.PosterURL, false
		} else {
			continue // a library title the person cannot see
		}
		out = append(out, j)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func tmdbOf(ids map[string]string) int {
	n, _ := strconv.Atoi(ids[domain.ProviderTMDb])
	if n < 0 {
		return 0
	}
	return n
}

// setItemWatchlist puts a library title on the signed-in person's
// watchlist, or takes it off.
func (s *server) setItemWatchlist(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Watchlist bool `json:"watchlist"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx, u := r.Context(), principal(r).User
	it, err := s.Store.Items().Get(ctx, r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "watchlist", err)
		return
	}
	if it.Kind != domain.ItemMovie && it.Kind != domain.ItemShow {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "only movies and shows go on the watchlist")
		return
	}
	ids, err := s.Store.Metadata().ExternalIDs(ctx, it.ID)
	if err != nil {
		s.internalError(w, "watchlist", err)
		return
	}
	tmdb := tmdbOf(ids)
	if !req.Watchlist {
		if _, err := s.Store.Watchlist().RemoveItem(ctx, u.ID, it.ID); err != nil {
			s.internalError(w, "watchlist", err)
			return
		}
		if tmdb > 0 {
			if _, err := s.Store.Watchlist().RemoveTmdb(ctx, u.ID, it.Kind, tmdb); err != nil {
				s.internalError(w, "watchlist", err)
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"watchlist": false})
		return
	}
	e := &domain.WatchlistEntry{UserID: u.ID, Kind: it.Kind, ItemID: it.ID, TmdbID: tmdb}
	if !s.addWatchlist(w, r, e) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"watchlist": true})
}

// addWatchlist stores an entry within the person's limit; the check and the
// insert are one transaction, and adding what is on the list already works
// on a full list. False means an answer has been sent.
func (s *server) addWatchlist(w http.ResponseWriter, r *http.Request, e *domain.WatchlistEntry) bool {
	err := s.Store.InTx(r.Context(), func(tx db.Repos) error {
		return tx.Watchlist().Add(r.Context(), e, maxWatchlist)
	})
	switch {
	case errors.Is(err, db.ErrWatchlistFull):
		writeError(w, http.StatusUnprocessableEntity, "invalid", "the watchlist is full")
		return false
	case err != nil:
		s.internalError(w, "watchlist", err)
		return false
	}
	return true
}

// tmdbTitle reads {type} and {id} of a Discover title; false answers 404.
func tmdbTitle(w http.ResponseWriter, r *http.Request) (domain.ItemKind, int, bool) {
	var kind domain.ItemKind
	switch r.PathValue("type") {
	case domain.MediaMovie:
		kind = domain.ItemMovie
	case domain.MediaShow:
		kind = domain.ItemShow
	}
	id, err := strconv.Atoi(r.PathValue("id"))
	if kind == "" || err != nil || id <= 0 || id > 1<<31-2 {
		writeError(w, http.StatusNotFound, "not_found", "no such title")
		return "", 0, false
	}
	return kind, id, true
}

// putTmdbWatchlist puts a Discover title on the watchlist. When the title
// is already in a library the person can see, the library title goes on it
// instead; otherwise the entry waits until the title arrives.
func (s *server) putTmdbWatchlist(w http.ResponseWriter, r *http.Request) {
	kind, id, ok := tmdbTitle(w, r)
	if !ok || !s.mayDiscover(w, r) {
		return
	}
	ctx, u := r.Context(), principal(r).User
	here, err := s.Store.Requests().FindInLibrary(ctx, kind, domain.ProviderTMDb, strconv.Itoa(id))
	if err != nil {
		s.internalError(w, "watchlist", err)
		return
	}
	for _, m := range here {
		if !m.Available {
			continue
		}
		if vis, err := s.Store.Items().Visible(ctx, u.ID, m.ItemID); err != nil {
			s.internalError(w, "watchlist", err)
			return
		} else if vis {
			e := &domain.WatchlistEntry{UserID: u.ID, Kind: kind, ItemID: m.ItemID, TmdbID: id}
			if !s.addWatchlist(w, r, e) {
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"watchlist": true, "itemId": m.ItemID})
			return
		}
	}
	// The title as TMDb names it, from the server's own key; nothing the
	// client says about it is stored.
	client, _, err := s.Metadata.Client(ctx)
	if err != nil {
		s.internalError(w, "watchlist", err)
		return
	}
	if client == nil {
		s.requestError(w, "watchlist", requests.ErrNoTMDb)
		return
	}
	var m *metadata.ItemMeta
	if kind == domain.ItemMovie {
		m, err = client.Movie(ctx, strconv.Itoa(id))
	} else {
		m, err = client.Show(ctx, strconv.Itoa(id))
	}
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			writeError(w, http.StatusNotFound, "not_found", "TMDb does not know this title")
			return
		}
		s.requestError(w, "watchlist", err)
		return
	}
	e := &domain.WatchlistEntry{UserID: u.ID, Kind: kind, TmdbID: id, Title: m.Title, Year: m.Year}
	for _, im := range m.Images {
		if im.Kind == "poster" {
			if strings.HasPrefix(im.URL, "https://image.tmdb.org/") {
				e.PosterURL = im.URL
			}
			break
		}
	}
	if r := []rune(e.Title); len(r) > 300 {
		e.Title = string(r[:300]) // by characters: a cut inside one would be invalid UTF-8
	}
	if !s.addWatchlist(w, r, e) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"watchlist": true})
}

func (s *server) deleteTmdbWatchlist(w http.ResponseWriter, r *http.Request) {
	kind, id, ok := tmdbTitle(w, r)
	if !ok {
		return
	}
	if _, err := s.Store.Watchlist().RemoveTmdb(r.Context(), principal(r).User.ID, kind, id); err != nil {
		s.internalError(w, "watchlist", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ── what a title page adds ───────────────────────────────────────────────

// watchingState adds the signed-in person's own state of a title to its
// userData: thumbs, hidden from Continue Watching, on the watchlist.
func (s *server) watchingState(ctx context.Context, userID string, it *domain.Item, ud map[string]any) {
	if ratable(it.Kind) {
		n, err := s.Recommend.Rating(ctx, userID, it.ID)
		if err != nil {
			s.Log.Warn("rating", "err", err)
		}
		ud["rating"] = n
	}
	if target, ok := hideTarget(it); ok {
		hidden, err := s.Store.UserData().Hidden(ctx, userID, target)
		if err != nil {
			s.Log.Warn("hidden", "err", err)
		}
		ud["hiddenFromContinue"] = hidden
	}
	if it.Kind == domain.ItemMovie || it.Kind == domain.ItemShow {
		on, err := s.Store.Watchlist().Has(ctx, userID, it.ID)
		if err != nil {
			s.Log.Warn("watchlist", "err", err)
		}
		ud["watchlist"] = on
	}
}

// ── missing episodes ─────────────────────────────────────────────────────

type guideEntry struct {
	at    time.Time
	guide map[int][]metadata.AiredEpisode
}

var guideCache = struct {
	sync.Mutex
	m map[string]guideEntry
}{m: map[string]guideEntry{}}

const guideFor = 6 * time.Hour

// airedGuide is TMDb's list of aired episodes, kept for a few hours so
// opening show pages does not ask TMDb every time.
func (s *server) airedGuide(ctx context.Context, tmdbID string) (map[int][]metadata.AiredEpisode, error) {
	guideCache.Lock()
	e, ok := guideCache.m[tmdbID]
	guideCache.Unlock()
	if ok && time.Since(e.at) < guideFor {
		return e.guide, nil
	}
	g, err := s.Metadata.AiredGuide(ctx, tmdbID, time.Now())
	if err != nil {
		return nil, err
	}
	guideCache.Lock()
	if len(guideCache.m) > 500 {
		guideCache.m = map[string]guideEntry{}
	}
	guideCache.m[tmdbID] = guideEntry{time.Now(), g}
	guideCache.Unlock()
	return g, nil
}

type missingSeasonJSON struct {
	Season   int                     `json:"season"`
	Episodes []metadata.AiredEpisode `json:"episodes"`
}

// missingEpisodes lists the episodes of a show that TMDb says have aired and
// the library does not have (the same data the admin report uses), for the
// show or one of its seasons. It is empty unless the person switched it on.
func (s *server) missingEpisodes(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), principal(r).User
	out := map[string]any{"enabled": false, "seasons": []missingSeasonJSON{}}
	prefs := watchPrefsOf(u)
	if !prefs.ShowMissingEpisodes {
		writeJSON(w, http.StatusOK, out)
		return
	}
	out["enabled"] = true
	it, err := s.Store.Items().Get(ctx, r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "missing episodes", err)
		return
	}
	showID, only := it.ID, -1
	switch it.Kind {
	case domain.ItemShow:
	case domain.ItemSeason:
		showID = it.ShowID
		if it.IndexNumber != nil {
			only = *it.IndexNumber
		}
	default:
		writeError(w, http.StatusUnprocessableEntity, "invalid", "missing episodes are for shows and seasons")
		return
	}
	ids, err := s.Store.Metadata().ExternalIDs(ctx, showID)
	if err != nil {
		s.internalError(w, "missing episodes", err)
		return
	}
	if ids[domain.ProviderTMDb] == "" || (it.Kind == domain.ItemSeason && only < 0) {
		writeJSON(w, http.StatusOK, out)
		return
	}
	guide, err := s.airedGuide(ctx, ids[domain.ProviderTMDb])
	if err != nil {
		// No key, or TMDb is not reachable: the page works without it.
		if !errors.Is(err, metadata.ErrNoTMDbKey) {
			s.Log.Warn("missing episodes", "err", err)
		}
		out["unavailable"] = true
		writeJSON(w, http.StatusOK, out)
		return
	}
	eps, err := s.Store.Metadata().ShowEpisodes(ctx, showID)
	if err != nil {
		s.internalError(w, "missing episodes", err)
		return
	}
	have := map[[2]int]bool{}
	for _, ep := range eps {
		if !ep.Available || ep.ParentIndexNumber == nil || ep.IndexNumber == nil {
			continue
		}
		end := *ep.IndexNumber
		if ep.IndexNumberEnd != nil {
			end = *ep.IndexNumberEnd
		}
		for n := *ep.IndexNumber; n <= end; n++ {
			have[[2]int{*ep.ParentIndexNumber, n}] = true
		}
	}
	var seasons []int
	for n := range guide {
		if n > 0 && (only < 0 || n == only) { // specials are rarely collected
			seasons = append(seasons, n)
		}
	}
	sort.Ints(seasons)
	list := []missingSeasonJSON{}
	for _, n := range seasons {
		var miss []metadata.AiredEpisode
		for _, e := range guide[n] {
			if !have[[2]int{n, e.Number}] {
				if prefs.HideSpoilers {
					e.Title = "" // unwatched: only the number
				}
				miss = append(miss, e)
			}
		}
		if len(miss) > 0 {
			list = append(list, missingSeasonJSON{Season: n, Episodes: miss})
		}
	}
	out["seasons"] = list
	writeJSON(w, http.StatusOK, out)
}
