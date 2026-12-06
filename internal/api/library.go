package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/jobs"
	"muncher/internal/library"
	"muncher/internal/metadata"
	"muncher/internal/subtitle"
)

// ── JSON shapes ──────────────────────────────────────────────────────────

type libraryJSON struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Kind       string     `json:"kind"`
	Paths      []string   `json:"paths,omitempty"` // admins only
	LastScanAt *time.Time `json:"lastScanAt,omitempty"`
	// AnimeTitles: anime libraries show English ("english") or romaji names.
	AnimeTitles string `json:"animeTitles,omitempty"`
	Counts      struct {
		Movies       int64 `json:"movies"`
		Shows        int64 `json:"shows"`
		Episodes     int64 `json:"episodes"`
		Artists      int64 `json:"artists"`
		Albums       int64 `json:"albums"`
		Tracks       int64 `json:"tracks"`
		Photos       int64 `json:"photos"`
		HomeVideos   int64 `json:"homeVideos"`
		Files        int64 `json:"files"`
		MissingFiles int64 `json:"missingFiles"`
	} `json:"counts"`
}

type cardJSON struct {
	ID                string     `json:"id"`
	Kind              string     `json:"kind"`
	Title             string     `json:"title"`
	Year              *int       `json:"year,omitempty"`
	IndexNumber       *int       `json:"indexNumber,omitempty"`
	ParentIndexNumber *int       `json:"parentIndexNumber,omitempty"`
	RuntimeMs         *int64     `json:"runtimeMs,omitempty"`
	AddedAt           time.Time  `json:"addedAt"`
	ShowID            string     `json:"showId,omitempty"`
	ShowTitle         string     `json:"showTitle,omitempty"`
	Played            bool       `json:"played"`
	PositionMs        int64      `json:"positionMs"`
	EpisodeCount      int64      `json:"episodeCount,omitempty"`
	UnplayedCount     int64      `json:"unplayedCount,omitempty"`
	LastPlayedAt      *time.Time `json:"lastPlayedAt,omitempty"`
	NewEpisodes       int        `json:"newEpisodes,omitempty"` // recently added, grouped by show
	// NextUp: the next episode of a show the person is watching, not one they started.
	NextUp bool `json:"nextUp,omitempty"`
	// Spoiler: an unwatched episode whose title was held back; show its still blurred.
	Spoiler    bool   `json:"spoiler,omitempty"`
	PosterID   string `json:"posterId,omitempty"`
	BackdropID string `json:"backdropId,omitempty"`
}

func toCard(c *domain.ItemCard) cardJSON {
	return cardJSON{
		ID: c.ID, Kind: string(c.Kind), Title: c.Title, Year: c.Year, IndexNumber: c.IndexNumber,
		ParentIndexNumber: c.ParentIndexNumber, RuntimeMs: c.RuntimeMs, AddedAt: c.AddedAt, ShowID: c.ShowID,
		ShowTitle: c.ShowTitle, Played: c.Played, PositionMs: c.PositionMs, EpisodeCount: c.EpisodeCount,
		UnplayedCount: c.UnplayedCount, LastPlayedAt: c.LastPlayedAt, PosterID: c.PosterID, BackdropID: c.BackdropID,
	}
}

func toCards(cs []*domain.ItemCard) []cardJSON {
	out := make([]cardJSON, len(cs))
	for i, c := range cs {
		out[i] = toCard(c)
	}
	return out
}

func (s *server) libraryJSON(r *http.Request, l *domain.Library, admin bool) (libraryJSON, error) {
	out := libraryJSON{ID: l.ID, Name: l.Name, Kind: string(l.Kind), LastScanAt: l.LastScanAt}
	if l.Kind == domain.LibraryAnime {
		out.AnimeTitles = string(metadata.AnimeTitlesOf(l))
	}
	if admin {
		out.Paths = l.Paths
	}
	c, err := s.Store.Libraries().Counts(r.Context(), l.ID)
	if err != nil {
		return out, err
	}
	out.Counts.Movies, out.Counts.Shows, out.Counts.Episodes = c.Movies, c.Shows, c.Episodes
	out.Counts.Artists, out.Counts.Albums, out.Counts.Tracks = c.Artists, c.Albums, c.Tracks
	out.Counts.Photos, out.Counts.HomeVideos = c.Photos, c.HomeVideos
	if admin {
		out.Counts.Files, out.Counts.MissingFiles = c.Files, c.MissingFiles
		return out, nil
	}
	// An age limit hides titles: count only what this viewer can see, so the
	// totals do not tell how much is hidden.
	if u := principal(r).User; u.MaxAge != nil {
		hidden := false
		for _, k := range []struct {
			kind domain.ItemKind
			n    *int64
		}{{domain.ItemMovie, &out.Counts.Movies}, {domain.ItemShow, &out.Counts.Shows},
			{domain.ItemArtist, &out.Counts.Artists}} {
			if *k.n == 0 {
				continue
			}
			v, err := s.Store.Items().CountTopOfKind(r.Context(), u.ID, l.ID, k.kind, "")
			if err != nil {
				return out, err
			}
			if v != *k.n {
				hidden = true
				*k.n = v
			}
		}
		if hidden {
			// Episodes, albums and tracks of hidden titles are not counted
			// per viewer; leave them out rather than give the whole numbers.
			out.Counts.Episodes, out.Counts.Albums, out.Counts.Tracks = 0, 0, 0
		}
	}
	return out, nil
}

func (s *server) libraryError(w http.ResponseWriter, what string, err error) {
	var ve *library.ValidationError
	switch {
	case errors.As(err, &ve):
		writeError(w, http.StatusUnprocessableEntity, "invalid", ve.Msg)
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "not found")
	default:
		s.internalError(w, what, err)
	}
}

// ── libraries ────────────────────────────────────────────────────────────

func (s *server) listLibraries(w http.ResponseWriter, r *http.Request) {
	libs, err := s.Store.Libraries().List(r.Context())
	if err != nil {
		s.internalError(w, "list libraries", err)
		return
	}
	admin := principal(r).User.Role.IsAdmin()
	out := make([]libraryJSON, 0, len(libs))
	for _, l := range libs {
		if !admin {
			ok, err := s.Store.Users().LibraryVisible(r.Context(), principal(r).User.ID, l.ID)
			if err != nil {
				s.internalError(w, "library access", err)
				return
			}
			if !ok {
				continue
			}
		}
		j, err := s.libraryJSON(r, l, admin)
		if err != nil {
			s.internalError(w, "library counts", err)
			return
		}
		out = append(out, j)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) createLibrary(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name  string   `json:"name"`
		Kind  string   `json:"kind"`
		Paths []string `json:"paths"`
		// AnimeTitles: anime libraries only; "english" (the default) or "romaji".
		AnimeTitles string `json:"animeTitles"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	titles := metadata.AnimeTitles(req.AnimeTitles)
	if titles != "" && titles != metadata.AnimeTitlesEnglish && titles != metadata.AnimeTitlesRomaji {
		writeError(w, http.StatusUnprocessableEntity, "invalid", `animeTitles must be "english" or "romaji"`)
		return
	}
	l, err := s.Library.Create(r.Context(), req.Name, domain.LibraryKind(req.Kind), req.Paths, principal(r).User)
	if err != nil {
		s.libraryError(w, "create library", err)
		return
	}
	if l.Kind == domain.LibraryAnime && titles != "" {
		if err := metadata.SetAnimeTitles(l, titles); err == nil {
			l.UpdatedAt = db.Now()
			if err := s.Store.Libraries().Update(r.Context(), l); err != nil {
				s.internalError(w, "save anime titles", err)
				return
			}
		}
	}
	j, err := s.libraryJSON(r, l, true)
	if err != nil {
		s.internalError(w, "library counts", err)
		return
	}
	writeJSON(w, http.StatusCreated, j)
}

func (s *server) updateLibrary(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name  *string  `json:"name"`
		Paths []string `json:"paths"`
		// AnimeTitles: anime libraries only; a change fetches every title's
		// details again.
		AnimeTitles *string `json:"animeTitles"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	l, err := s.Library.Update(r.Context(), r.PathValue("id"), req.Name, req.Paths, principal(r).User)
	if err != nil {
		s.libraryError(w, "update library", err)
		return
	}
	if req.AnimeTitles != nil && l.Kind == domain.LibraryAnime {
		want := metadata.AnimeTitles(*req.AnimeTitles)
		if want != metadata.AnimeTitlesOf(l) {
			if err := metadata.SetAnimeTitles(l, want); err != nil {
				writeError(w, http.StatusUnprocessableEntity, "invalid", `animeTitles must be "english" or "romaji"`)
				return
			}
			l.UpdatedAt = db.Now()
			if err := s.Store.Libraries().Update(r.Context(), l); err != nil {
				s.internalError(w, "save anime titles", err)
				return
			}
			if _, err := metadata.QueueLibrary(r.Context(), s.Runner, metadata.LibraryPayload{LibraryID: l.ID, All: true}); err != nil {
				s.Log.Warn("queue metadata refresh", "library", l.ID, "err", err)
			}
		}
	}
	j, err := s.libraryJSON(r, l, true)
	if err != nil {
		s.internalError(w, "library counts", err)
		return
	}
	writeJSON(w, http.StatusOK, j)
}

func (s *server) deleteLibrary(w http.ResponseWriter, r *http.Request) {
	if err := s.Library.Delete(r.Context(), r.PathValue("id"), principal(r).User); err != nil {
		s.libraryError(w, "delete library", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) scanLibrary(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.Store.Libraries().Get(r.Context(), id); err != nil {
		s.libraryError(w, "get library", err)
		return
	}
	j, err := s.Library.Scan(r.Context(), id)
	if err != nil {
		s.internalError(w, "queue scan", err)
		return
	}
	writeJSON(w, http.StatusAccepted, jobs.View(j))
}

func (s *server) removeMissing(w http.ResponseWriter, r *http.Request) {
	n, err := s.Library.RemoveMissing(r.Context(), r.PathValue("id"), principal(r).User)
	if err != nil {
		s.libraryError(w, "remove missing", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removedItems": n})
}

// browseFolders lists sub-folders for the library folder picker. Admins only;
// it shows folder names, never file names or contents.
func (s *server) browseFolders(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	if p == "" {
		p = string(filepath.Separator)
	}
	if !filepath.IsAbs(p) {
		writeError(w, http.StatusBadRequest, "bad_request", "path must be absolute")
		return
	}
	p = filepath.Clean(p)
	entries, err := os.ReadDir(p)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "unreadable", "cannot open "+p)
		return
	}
	type dirJSON struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	dirs := []dirJSON{}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		isDir := e.IsDir()
		if e.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(p, e.Name())); err == nil {
				isDir = st.IsDir()
			}
		}
		if isDir {
			dirs = append(dirs, dirJSON{Name: e.Name(), Path: filepath.Join(p, e.Name())})
		}
	}
	sort.Slice(dirs, func(i, j int) bool { return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name) })
	parent := filepath.Dir(p)
	if parent == p {
		parent = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": p, "parent": parent, "dirs": dirs})
}

// ── browsing ─────────────────────────────────────────────────────────────

func (s *server) libraryItems(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.Store.Libraries().Get(r.Context(), id); err != nil {
		s.libraryError(w, "get library", err)
		return
	}
	q := r.URL.Query()
	sortBy := q.Get("sort")
	switch sortBy {
	case "", db.SortTitle:
		sortBy = db.SortTitle
	case db.SortAdded, db.SortYear, db.SortRating:
	default:
		writeError(w, http.StatusBadRequest, "bad_request", "sort must be title, added, year or rating")
		return
	}
	limit, ok := queryLimit(w, r, 100, 500)
	if !ok {
		return
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 {
		offset = 0
	}
	user := principal(r).User.ID
	genre := q.Get("genre")
	// Mixed libraries (anime, documentaries) can be narrowed to movies or shows.
	var kind domain.ItemKind
	switch t := q.Get("type"); t {
	case "":
	case "movie", "show":
		kind = domain.ItemKind(t)
	default:
		writeError(w, http.StatusBadRequest, "bad_request", "type must be movie or show")
		return
	}
	total, err := s.Store.Items().CountTopOfKind(r.Context(), user, id, kind, genre)
	if err != nil {
		s.internalError(w, "count items", err)
		return
	}
	// reverse=true lists oldest, lowest or Z first: the same order read from
	// its end, so a page of the reversed list is a page from the other side.
	reverse := q.Get("reverse") == "true"
	from, n := offset, limit
	if reverse {
		end := int(total) - offset
		from, n = max(0, end-limit), min(limit, end)
	}
	cards := []*domain.ItemCard{}
	if n > 0 {
		cards, err = s.Store.Items().TopCardsOfKind(r.Context(), user, id, kind, sortBy, genre, n, from)
		if err != nil {
			s.internalError(w, "list items", err)
			return
		}
	}
	if reverse {
		slices.Reverse(cards)
	}
	writeJSON(w, http.StatusOK, map[string]any{"total": total, "items": s.cards(r.Context(), principal(r).User, cards)})
}

func (s *server) home(w http.ResponseWriter, r *http.Request) {
	user := principal(r).User.ID
	cw, err := s.continueRow(r.Context(), principal(r).User)
	if err != nil {
		s.internalError(w, "continue watching", err)
		return
	}
	recent, err := s.Store.Items().RecentlyAdded(r.Context(), user, 60)
	if err != nil {
		s.internalError(w, "recently added", err)
		return
	}
	// Episodes are grouped under their show: "Lost — 3 new episodes".
	out := []cardJSON{}
	byShow := map[string]int{}
	for _, c := range recent {
		if c.Kind == domain.ItemEpisode && c.ShowID != "" {
			if i, ok := byShow[c.ShowID]; ok {
				out[i].NewEpisodes++
				continue
			}
			card := cardJSON{ID: c.ShowID, Kind: string(domain.ItemShow), Title: c.ShowTitle, AddedAt: c.AddedAt, NewEpisodes: 1,
				PosterID: c.PosterID, BackdropID: c.BackdropID}
			if !c.Played && watchPrefsOf(principal(r).User).HideSpoilers {
				card.BackdropID = "" // the first new episode's still would give it away
			}
			byShow[c.ShowID] = len(out)
			out = append(out, card)
			continue
		}
		out = append(out, toCard(c))
	}
	if len(out) > 20 {
		out = out[:20]
	}
	ids := make([]string, len(out))
	for i := range out {
		ids[i] = out[i].ID
	}
	if l := s.localizer(r.Context(), principal(r).User, ids...); l != nil {
		for i := range out {
			out[i].Title = l.title(out[i].ID, out[i].Title)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"continueWatching": cw, "recentlyAdded": out})
}

func (s *server) itemChildren(w http.ResponseWriter, r *http.Request) {
	cards, err := s.Store.Items().ChildCards(r.Context(), principal(r).User.ID, r.PathValue("id"))
	if err != nil {
		s.internalError(w, "children", err)
		return
	}
	writeJSON(w, http.StatusOK, s.cards(r.Context(), principal(r).User, cards))
}

type streamJSON struct {
	ID            string   `json:"id"`
	Index         int      `json:"index"`
	Kind          string   `json:"kind"`
	Codec         string   `json:"codec"`
	Profile       string   `json:"profile,omitempty"`
	Language      string   `json:"language,omitempty"`
	Title         string   `json:"title,omitempty"`
	Default       bool     `json:"default,omitempty"`
	Forced        bool     `json:"forced,omitempty"`
	External      bool     `json:"external,omitempty"`
	Width         *int     `json:"width,omitempty"`
	Height        *int     `json:"height,omitempty"`
	FrameRate     *float64 `json:"frameRate,omitempty"`
	BitDepth      *int     `json:"bitDepth,omitempty"`
	HDRFormat     string   `json:"hdrFormat,omitempty"`
	Channels      *int     `json:"channels,omitempty"`
	ChannelLayout string   `json:"channelLayout,omitempty"`
	// AudioFormat is the badge of an audio stream: atmos, dtsx, dtshdma, dts,
	// truehd or eac3; left out for other formats.
	AudioFormat string `json:"audioFormat,omitempty"`
	Bitrate     *int64 `json:"bitrate,omitempty"`
	WebVTT      bool   `json:"webVtt,omitempty"` // can be loaded as a browser text track
}

type fileJSON struct {
	ID          string        `json:"id"`
	Part        int           `json:"part"`
	Path        string        `json:"path,omitempty"` // admins only
	Size        int64         `json:"size"`
	Container   string        `json:"container"`
	DurationMs  *int64        `json:"durationMs,omitempty"`
	Missing     bool          `json:"missing"`
	ProbeError  string        `json:"probeError,omitempty"` // admins only (may contain paths)
	ProbeFailed bool          `json:"probeFailed,omitempty"`
	Streams     []streamJSON  `json:"streams"`
	Chapters    []chapterJSON `json:"chapters"`
}

type chapterJSON struct {
	StartMs int64  `json:"startMs"`
	EndMs   int64  `json:"endMs"`
	Title   string `json:"title,omitempty"`
}

type versionJSON struct {
	ID         string     `json:"id"`
	Label      string     `json:"label"`
	Edition    string     `json:"edition,omitempty"`
	Container  string     `json:"container"`
	DurationMs *int64     `json:"durationMs,omitempty"`
	Bitrate    *int64     `json:"bitrate,omitempty"`
	Width      *int       `json:"width,omitempty"`
	Height     *int       `json:"height,omitempty"`
	VideoCodec string     `json:"videoCodec,omitempty"`
	AudioCodec string     `json:"audioCodec,omitempty"`
	HDRFormat  string     `json:"hdrFormat,omitempty"`
	Files      []fileJSON `json:"files"`
}

func (s *server) itemDetail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := principal(r)
	admin := p.User.Role.IsAdmin()
	it, err := s.Store.Items().Get(ctx, r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get item", err)
		return
	}
	out := map[string]any{
		"id": it.ID, "kind": it.Kind, "libraryId": it.LibraryID, "title": it.Title, "year": it.Year,
		"indexNumber": it.IndexNumber, "indexNumberEnd": it.IndexNumberEnd, "parentIndexNumber": it.ParentIndexNumber,
		"premiereDate": it.PremiereDate, "runtimeMs": it.RuntimeMs, "overview": it.Overview,
		"available": it.Available, "addedAt": it.AddedAt,
	}
	// Breadcrumbs: the show and season an episode belongs to; the artist
	// and album of a track.
	if it.Kind.Music() {
		if it.ShowID != "" {
			if a, err := s.Store.Items().Get(ctx, it.ShowID); err == nil {
				out["artist"] = map[string]any{"id": a.ID, "title": a.Title}
			}
		}
		if it.Kind == domain.ItemTrack && it.ParentID != "" {
			if a, err := s.Store.Items().Get(ctx, it.ParentID); err == nil {
				out["album"] = map[string]any{"id": a.ID, "title": a.Title, "year": a.Year}
			}
			out["artists"] = library.TrackArtists(it)
		}
	} else if it.ShowID != "" {
		if show, err := s.Store.Items().Get(ctx, it.ShowID); err == nil {
			out["show"] = map[string]any{"id": show.ID, "title": show.Title, "year": show.Year}
		}
	}
	if it.Kind == domain.ItemEpisode && it.ParentID != "" {
		if season, err := s.Store.Items().Get(ctx, it.ParentID); err == nil {
			out["season"] = map[string]any{"id": season.ID, "title": season.Title, "indexNumber": season.IndexNumber}
		}
	}
	if err := s.metadataJSON(ctx, it, admin, out); err != nil {
		s.internalError(w, "item metadata", err)
		return
	}
	// Genres stay stored names (links filter by them); genreNames shows them.
	if g := s.genreNames(ctx, p.User); g != nil {
		if gs, ok := out["genres"].([]string); ok && len(gs) > 0 {
			shown := map[string]string{}
			for _, name := range gs {
				shown[name] = g.name(name)
			}
			out["genreNames"] = shown
		}
	}
	// The viewer's language. Admins also get the item's own text, which is
	// what editing changes.
	if l := s.localizer(ctx, p.User, it.ID, it.ShowID, it.ParentID); l != nil {
		if admin {
			out["ownText"] = map[string]any{"title": it.Title, "overview": it.Overview, "tagline": it.Tagline}
		}
		out["title"] = l.title(it.ID, it.Title)
		out["overview"] = l.overview(it.ID, it.Overview)
		out["tagline"] = l.tagline(it.ID, it.Tagline)
		if show, ok := out["show"].(map[string]any); ok {
			show["title"] = l.title(it.ShowID, show["title"].(string))
		}
		if season, ok := out["season"].(map[string]any); ok {
			season["title"] = l.title(it.ParentID, season["title"].(string))
		}
	}
	ud, err := s.Store.UserData().Get(ctx, p.User.ID, it.ID)
	switch {
	case err == nil:
		out["userData"] = map[string]any{"played": ud.Played, "playCount": ud.PlayCount, "positionMs": ud.PositionMs,
			"lastPlayedAt": ud.LastPlayedAt, "favorite": ud.Favorite, "locator": json.RawMessage(nonEmptyJSON(ud.Locator))}
	case errors.Is(err, db.ErrNotFound):
		out["userData"] = map[string]any{"played": false, "playCount": 0, "positionMs": 0, "favorite": false}
	default:
		s.internalError(w, "user data", err)
		return
	}
	if s.notInterested(ctx, p.User.ID, it) {
		out["userData"].(map[string]any)["notInterested"] = true
	}
	s.watchingState(ctx, p.User.ID, it, out["userData"].(map[string]any))
	// Hide spoilers: an unwatched episode shows only its number, and the
	// page blurs its still.
	if played, _ := out["userData"].(map[string]any)["played"].(bool); hideSpoiler(watchPrefsOf(p.User), it.Kind, played) {
		out["spoiler"] = true
		delete(out, "stillId") // the pictures are not sent at all
		delete(out, "backdropId")
		out["title"], out["overview"], out["tagline"], out["originalTitle"] = "", "", "", ""
		if it.IndexNumber != nil {
			out["title"] = fmt.Sprintf("Episode %d", *it.IndexNumber)
		}
	}

	if it.Kind.HasFiles() {
		versions, err := s.versionsJSON(r, it.ID, admin)
		if err != nil {
			s.internalError(w, "versions", err)
			return
		}
		out["versions"] = versions
	} else {
		children, err := s.Store.Items().ChildCards(ctx, p.User.ID, it.ID)
		if err != nil {
			s.internalError(w, "children", err)
			return
		}
		out["children"] = s.cards(ctx, p.User, children)
		if next, err := s.nextUp(r, it, children); err == nil && next != nil {
			out["nextUp"] = s.cards(ctx, p.User, []*domain.ItemCard{next})[0]
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) versionsJSON(r *http.Request, itemID string, admin bool) ([]versionJSON, error) {
	ctx := r.Context()
	versions, err := s.Store.Media().ListVersions(ctx, itemID)
	if err != nil {
		return nil, err
	}
	out := []versionJSON{}
	for _, v := range versions {
		files, err := s.Store.Media().ListFilesByVersion(ctx, v.ID)
		if err != nil {
			return nil, err
		}
		vj := versionJSON{
			ID: v.ID, Label: v.Label, Edition: v.Edition, Container: v.Container, DurationMs: v.DurationMs,
			Bitrate: v.Bitrate, Width: v.Width, Height: v.Height, VideoCodec: v.VideoCodec, AudioCodec: v.AudioCodec,
			HDRFormat: v.HDRFormat, Files: []fileJSON{},
		}
		for _, f := range files {
			fj := fileJSON{ID: f.ID, Part: f.PartIndex, Size: f.Size, Container: f.Container, DurationMs: f.DurationMs,
				Missing: f.MissingSince != nil, ProbeFailed: f.ProbeError != "", Streams: []streamJSON{}, Chapters: []chapterJSON{}}
			if admin {
				fj.Path, fj.ProbeError = f.Path, f.ProbeError
			}
			streams, err := s.Store.Media().ListStreams(ctx, f.ID)
			if err != nil {
				return nil, err
			}
			for _, st := range streams {
				fj.Streams = append(fj.Streams, streamJSON{
					ID: st.ID, Index: st.Index, Kind: st.Kind, Codec: st.Codec, Profile: st.Profile, Language: st.Language,
					Title: st.Title, Default: st.Default, Forced: st.Forced, External: st.External, Width: st.Width,
					Height: st.Height, FrameRate: st.FrameRate, BitDepth: st.BitDepth, HDRFormat: st.HDRFormat,
					Channels: st.Channels, ChannelLayout: st.ChannelLayout, Bitrate: st.Bitrate,
					WebVTT:      st.External && subtitle.BrowserReady(st.Codec),
					AudioFormat: audioFormatOf(st),
				})
			}
			chapters, err := s.Store.Media().ListChapters(ctx, f.ID)
			if err != nil {
				return nil, err
			}
			for _, c := range chapters {
				fj.Chapters = append(fj.Chapters, chapterJSON{StartMs: c.StartMs, EndMs: c.EndMs, Title: c.Title})
			}
			if vj.Container == "" {
				vj.Container = f.Container
			}
			vj.Files = append(vj.Files, fj)
		}
		out = append(out, vj)
	}
	return out, nil
}

// nextUp is the episode to play next: the one in progress, else the first
// unwatched one (specials last).
func (s *server) nextUp(r *http.Request, it *domain.Item, children []*domain.ItemCard) (*domain.ItemCard, error) {
	user := principal(r).User.ID
	var episodes []*domain.ItemCard
	switch it.Kind {
	case domain.ItemSeason:
		episodes = children
	case domain.ItemShow:
		var specials []*domain.ItemCard
		for _, season := range children {
			eps, err := s.Store.Items().ChildCards(r.Context(), user, season.ID)
			if err != nil {
				return nil, err
			}
			if season.IndexNumber != nil && *season.IndexNumber == 0 {
				specials = append(specials, eps...)
				continue
			}
			episodes = append(episodes, eps...)
		}
		episodes = append(episodes, specials...)
	}
	for _, e := range episodes {
		if e.PositionMs > 0 && !e.Played {
			return e, nil
		}
	}
	for _, e := range episodes {
		if !e.Played {
			return e, nil
		}
	}
	return nil, nil
}

// ── playback ─────────────────────────────────────────────────────────────

func (s *server) reportProgress(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PositionMs int64 `json:"positionMs"`
		DurationMs int64 `json:"durationMs"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	d, err := library.ReportProgress(r.Context(), s.Store, principal(r).User.ID, r.PathValue("id"), req.PositionMs, req.DurationMs)
	switch {
	case errors.Is(err, library.ErrNotPlayable):
		writeError(w, http.StatusUnprocessableEntity, "not_playable", err.Error())
	case err != nil:
		s.libraryError(w, "progress", err)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"played": d.Played, "playCount": d.PlayCount, "positionMs": d.PositionMs})
	}
}

func (s *server) setPlayed(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Played bool `json:"played"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := library.SetPlayed(r.Context(), s.Store, principal(r).User.ID, r.PathValue("id"), req.Played); err != nil {
		s.libraryError(w, "set played", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

var mimeTypes = map[string]string{
	"mp4": "video/mp4", "mov": "video/quicktime", "webm": "video/webm", "mkv": "video/x-matroska",
	"ts": "video/mp2t", "avi": "video/x-msvideo",
	"mp3": "audio/mpeg", "flac": "audio/flac", "ogg": "audio/ogg", "wav": "audio/wav", "aac": "audio/aac",
}

// safeFile resolves a catalogue file and checks it still lies inside one of
// its library's folders (symlinks resolved), so a stale or tampered row can
// never serve an arbitrary path. Handlers that send the bytes themselves use
// openSafe instead, which keeps the checked handle.
func (s *server) safeFile(r *http.Request, id string) (string, *domain.MediaFile, error) {
	fh, real, f, err := s.openSafe(r, id)
	if err != nil {
		return "", nil, err
	}
	fh.Close()
	return real, f, nil
}

// openSafe opens a catalogue file through an os.Root of its library folder:
// a folder swapped for a symlink after the check cannot lead the open
// outside the library. The caller closes the file.
func (s *server) openSafe(r *http.Request, id string) (*os.File, string, *domain.MediaFile, error) {
	f, err := s.Store.Media().GetFile(r.Context(), id)
	if err != nil {
		return nil, "", nil, err
	}
	fh, real, err := library.OpenFile(r.Context(), s.Store, f)
	if err != nil {
		return nil, "", nil, err
	}
	return fh, real, f, nil
}

// libraryRoots returns a library's folders (nil if it cannot be read).
func (s *server) libraryRoots(r *http.Request, libraryID string) []string {
	lib, err := s.Store.Libraries().Get(r.Context(), libraryID)
	if err != nil {
		return nil
	}
	return lib.Paths
}

// resolveInLibrary resolves symlinks in p and checks that the real path lies
// inside one of the library's (also resolved) folders.
func (s *server) resolveInLibrary(r *http.Request, libraryID, p string) (string, error) {
	lib, err := s.Store.Libraries().Get(r.Context(), libraryID)
	if err != nil {
		return "", err
	}
	fh, real, err := library.OpenIn(lib.Paths, p)
	if err != nil {
		return "", err
	}
	fh.Close()
	return real, nil
}

// streamFile sends a media file with HTTP range support (direct play).
func (s *server) streamFile(w http.ResponseWriter, r *http.Request) {
	fh, _, f, err := s.openSafe(r, r.PathValue("id"))
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "file not available")
		return
	}
	if err != nil {
		s.Log.Warn("refused to stream file", "file", r.PathValue("id"), "err", err)
		writeError(w, http.StatusForbidden, "forbidden", "file not allowed")
		return
	}
	defer fh.Close()
	if !s.streamAllowed(r, principal(r).User, f) {
		writeError(w, http.StatusForbidden, "forbidden", "above the streaming quality allowed for your account; play it through the player")
		return
	}
	st, err := fh.Stat()
	if err != nil {
		s.internalError(w, "stat media file", err)
		return
	}
	if !st.Mode().IsRegular() {
		// A Blu-ray folder: only ever converted, never sent as it is.
		writeError(w, http.StatusNotFound, "not_found", "this title is only played converted")
		return
	}
	if mt, ok := mimeTypes[f.Container]; ok {
		w.Header().Set("Content-Type", mt)
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	http.ServeContent(w, r, "", st.ModTime(), fh)
}

// subtitleVTT serves an external text subtitle as WebVTT.
func (s *server) subtitleVTT(w http.ResponseWriter, r *http.Request) {
	st, err := s.Store.Media().GetStream(r.Context(), r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get subtitle", err)
		return
	}
	s.serveVTT(w, r, st)
}

// serveVTT sends a text subtitle (embedded or next to the video) as WebVTT.
func (s *server) serveVTT(w http.ResponseWriter, r *http.Request, st *domain.Stream) {
	if st.Kind != "subtitle" || !subtitle.IsText(st.Codec) {
		writeError(w, http.StatusUnprocessableEntity, "not_text", "picture subtitles are burned into the video instead")
		return
	}
	videoPath, f, err := s.safeFile(r, st.FileID)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "subtitle not available")
		return
	}
	if !st.External {
		// Embedded in the video: extracted by FFmpeg and cached.
		s.convertedSubtitle(w, r, st, videoPath, st.Index)
		return
	}
	// The subtitle must sit next to its video, and its real path (symlinks
	// resolved) must lie inside the library's folders.
	if filepath.Dir(st.ExternalPath) != filepath.Dir(f.Path) {
		writeError(w, http.StatusForbidden, "forbidden", "subtitle not allowed")
		return
	}
	real, err := s.resolveInLibrary(r, f.LibraryID, st.ExternalPath)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "subtitle not available")
		return
	}
	if err != nil {
		s.Log.Warn("refused subtitle outside library", "stream", st.ID, "err", err)
		writeError(w, http.StatusForbidden, "forbidden", "subtitle not allowed")
		return
	}
	if !subtitle.BrowserReady(st.Codec) {
		// ASS, SSA and other text formats: converted by FFmpeg.
		s.convertedSubtitle(w, r, st, real, -1)
		return
	}
	// Open once and check the opened file, so it cannot be swapped in between.
	fh, err := os.Open(real)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "subtitle not available")
		return
	}
	defer fh.Close()
	info, err := fh.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 20<<20 {
		writeError(w, http.StatusNotFound, "not_found", "subtitle not available")
		return
	}
	data, err := io.ReadAll(io.LimitReader(fh, 20<<20))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "subtitle not available")
		return
	}
	if st.Codec == "subrip" {
		data = subtitle.SRTToVTT(data, st.Language)
	} else {
		data = subtitle.VTT(data, st.Language)
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=300")
	_, _ = w.Write(data)
}

func (s *server) convertedSubtitle(w http.ResponseWriter, r *http.Request, st *domain.Stream, file string, index int) {
	if s.Playback == nil || s.Playback.Subs == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "subtitle conversion needs FFmpeg")
		return
	}
	data, err := s.Playback.Subs.WebVTT(r.Context(), st.ID, file, index, st.Language)
	if err != nil {
		s.Log.Warn("subtitle conversion failed", "stream", st.ID, "err", err)
		writeError(w, http.StatusUnprocessableEntity, "conversion_failed", "this subtitle could not be converted")
		return
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=300")
	_, _ = w.Write(subtitle.VTT(data, st.Language))
}
