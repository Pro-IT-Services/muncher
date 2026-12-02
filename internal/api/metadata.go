package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/events"
	"muncher/internal/images"
	"muncher/internal/jobs"
	"muncher/internal/metadata"
)

// ── artwork ──────────────────────────────────────────────────────────────

func (s *server) image(w http.ResponseWriter, r *http.Request) {
	img, err := s.Store.Metadata().GetImage(r.Context(), r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get image", err)
		return
	}
	path, err := s.Images.File(r.Context(), img)
	switch {
	case err == nil:
		images.Serve(w, r, path)
	case errors.Is(err, db.ErrNotFound), errors.Is(err, images.ErrNotAllowed):
		writeError(w, http.StatusNotFound, "not_found", "image not available")
	case errors.Is(err, context.Canceled):
	default:
		s.Log.Warn("image unavailable", "image", img.ID, "err", err)
		writeError(w, http.StatusBadGateway, "upstream", "the image could not be fetched")
	}
}

// selectedImages returns the chosen image id of each kind.
func selectedImages(list []*domain.Image) map[string]string {
	out := map[string]string{}
	for _, m := range list {
		if m.Selected {
			if _, ok := out[m.Kind]; !ok {
				out[m.Kind] = m.ID
			}
		}
	}
	return out
}

// ── search and browsing by metadata ──────────────────────────────────────

type personHitJSON struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	ImageID string `json:"imageId,omitempty"`
	Credits int64  `json:"credits"`
}

func (s *server) search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len([]rune(q)) > 200 {
		writeError(w, http.StatusBadRequest, "bad_request", "query too long")
		return
	}
	limit, ok := queryLimit(w, r, 30, 100)
	if !ok {
		return
	}
	out := map[string]any{"items": []cardJSON{}, "people": []personHitJSON{}}
	if q == "" {
		writeJSON(w, http.StatusOK, out)
		return
	}
	cards, err := s.Store.Metadata().Search(r.Context(), principal(r).User.ID, q, limit)
	if err != nil {
		s.internalError(w, "search", err)
		return
	}
	out["items"] = toCards(cards)
	people, err := s.Store.Metadata().SearchPeople(r.Context(), principal(r).User.ID, q, 12)
	if err != nil {
		s.internalError(w, "search people", err)
		return
	}
	hits := make([]personHitJSON, len(people))
	for i, p := range people {
		hits[i] = personHitJSON{p.ID, p.Name, p.ImageID, p.Credits}
	}
	out["people"] = hits
	writeJSON(w, http.StatusOK, out)
}

func (s *server) person(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, err := s.Store.Metadata().GetPerson(ctx, r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get person", err)
		return
	}
	imgs, err := s.Store.Metadata().PersonImages(ctx, p.ID)
	if err != nil {
		s.internalError(w, "person images", err)
		return
	}
	cards, err := s.Store.Metadata().PersonCards(ctx, principal(r).User.ID, p.ID)
	if err != nil {
		s.internalError(w, "person items", err)
		return
	}
	imageID := ""
	if len(imgs) > 0 {
		imageID = imgs[0].ID
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": p.ID, "name": p.Name, "birthday": p.Birthday, "biography": p.Biography, "imageId": imageID,
		"externalIds": nonEmpty(map[string]string{domain.ProviderTMDb: p.TmdbID, domain.ProviderIMDb: p.ImdbID}),
		"items":       toCards(cards),
	})
}

func (s *server) collection(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, err := s.Store.Metadata().GetCollection(ctx, r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get collection", err)
		return
	}
	imgs, err := s.Store.Metadata().CollectionImages(ctx, c.ID)
	if err != nil {
		s.internalError(w, "collection images", err)
		return
	}
	cards, err := s.Store.Metadata().CollectionCards(ctx, principal(r).User.ID, c.ID)
	if err != nil {
		s.internalError(w, "collection items", err)
		return
	}
	sel := selectedImages(imgs)
	writeJSON(w, http.StatusOK, map[string]any{
		"id": c.ID, "libraryId": c.LibraryID, "title": c.Title, "overview": c.Overview,
		"posterId": sel[domain.ImagePoster], "backdropId": sel[domain.ImageBackdrop], "items": toCards(cards),
	})
}

func (s *server) libraryGenres(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.Store.Libraries().Get(r.Context(), id); err != nil {
		s.libraryError(w, "get library", err)
		return
	}
	list, err := s.Store.Metadata().LibraryGenres(r.Context(), principal(r).User.ID, id)
	if err != nil {
		s.internalError(w, "genres", err)
		return
	}
	type genreJSON struct {
		Name  string `json:"name"`
		Items int64  `json:"items"`
	}
	out := make([]genreJSON, len(list))
	for i, g := range list {
		out[i] = genreJSON{g.Name, g.Items}
	}
	writeJSON(w, http.StatusOK, out)
}

func nonEmpty(m map[string]string) map[string]string {
	for k, v := range m {
		if v == "" {
			delete(m, k)
		}
	}
	return m
}

// metadataJSON adds an item's descriptive metadata to its detail response.
func (s *server) metadataJSON(ctx context.Context, it *domain.Item, admin bool, out map[string]any) error {
	md := s.Store.Metadata()
	out["originalTitle"] = it.OriginalTitle
	out["tagline"] = it.Tagline
	out["contentRating"] = it.ContentRating
	out["communityRating"] = it.CommunityRating
	out["status"] = it.Status
	out["matchState"] = it.MatchState
	type ratingJSON struct {
		Source string  `json:"source"`
		Value  float64 `json:"value"`
		Votes  *int    `json:"votes,omitempty"`
	}
	ratings := []ratingJSON{}
	if it.Kind == domain.ItemMovie || it.Kind == domain.ItemShow {
		rs, err := md.Ratings(ctx, it.ID)
		if err != nil {
			return err
		}
		for _, r := range rs {
			ratings = append(ratings, ratingJSON{r.Source, r.Value, r.Votes})
		}
	}
	out["ratings"] = ratings

	imgs, err := md.ItemImages(ctx, it.ID)
	if err != nil {
		return err
	}
	sel := selectedImages(imgs)
	poster, backdrop := sel[domain.ImagePoster], sel[domain.ImageBackdrop]
	if it.Kind == domain.ItemEpisode && backdrop == "" {
		backdrop = sel[domain.ImageStill]
	}
	// Seasons and episodes borrow the show's artwork when they have none.
	if (poster == "" || backdrop == "") && it.ShowID != "" {
		showImgs, err := md.ItemImages(ctx, it.ShowID)
		if err != nil {
			return err
		}
		ss := selectedImages(showImgs)
		if poster == "" {
			poster = ss[domain.ImagePoster]
		}
		if backdrop == "" {
			backdrop = ss[domain.ImageBackdrop]
		}
		if sel[domain.ImageLogo] == "" {
			sel[domain.ImageLogo] = ss[domain.ImageLogo]
		}
	}
	out["posterId"], out["backdropId"], out["logoId"] = poster, backdrop, sel[domain.ImageLogo]
	if it.Kind == domain.ItemEpisode {
		out["stillId"] = sel[domain.ImageStill]
	}

	tags, err := md.ItemTags(ctx, it.ID)
	if err != nil {
		return err
	}
	byKind := map[string][]string{"genre": {}, "studio": {}, "network": {}, "country": {}}
	for _, t := range tags {
		byKind[t.Kind] = append(byKind[t.Kind], t.Name)
	}
	out["genres"], out["studios"], out["networks"] = byKind["genre"], byKind["studio"], byKind["network"]

	credits, err := md.ItemCredits(ctx, it.ID)
	if err != nil {
		return err
	}
	type creditJSON struct {
		PersonID  string `json:"personId"`
		Name      string `json:"name"`
		Role      string `json:"role"`
		Character string `json:"character,omitempty"`
		ImageID   string `json:"imageId,omitempty"`
	}
	cast, crew := []creditJSON{}, []creditJSON{}
	for _, c := range credits {
		cj := creditJSON{c.PersonID, c.Name, c.Role, c.Character, c.ImageID}
		if c.Role == "actor" || c.Role == "guest" {
			if len(cast) < 40 {
				cast = append(cast, cj)
			}
		} else {
			crew = append(crew, cj)
		}
	}
	out["cast"], out["crew"] = cast, crew

	colls, err := md.ItemCollections(ctx, it.ID)
	if err != nil {
		return err
	}
	type collJSON struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	cj := make([]collJSON, len(colls))
	for i, c := range colls {
		cj[i] = collJSON{c.ID, c.Title}
	}
	out["collections"] = cj

	ids, err := md.ExternalIDs(ctx, it.ID)
	if err != nil {
		return err
	}
	ext := map[string]string{}
	for _, k := range []string{domain.ProviderTMDb, domain.ProviderIMDb, domain.ProviderTVDB, domain.ProviderMusicBrainz,
		domain.ProviderMusicBrainzAlbum, domain.ProviderMusicBrainzGroup, domain.ProviderMusicBrainzAlbumArt} {
		if ids[k] != "" {
			ext[k] = ids[k]
		}
	}
	out["externalIds"] = ext
	if admin {
		out["sortTitle"] = it.SortTitle
		locked := []string{}
		for _, f := range domain.EditableFields {
			if strings.Contains(it.LockedFields, `"`+f+`"`) {
				locked = append(locked, f)
			}
		}
		out["lockedFields"] = locked
		out["metadataRefreshedAt"] = it.MetadataRefreshedAt
	}
	return nil
}

// ── admin: settings ──────────────────────────────────────────────────────

type metadataSettingsJSON struct {
	Language         string `json:"language"`
	Country          string `json:"country"`
	HasKey           bool   `json:"hasKey"`
	KeyFromEnv       bool   `json:"keyFromEnv"`
	HasOMDbKey       bool   `json:"hasOmdbKey"`
	OMDbKeyFromEnv   bool   `json:"omdbKeyFromEnv"`
	HasFanartKey     bool   `json:"hasFanartKey"`
	FanartKeyFromEnv bool   `json:"fanartKeyFromEnv"`
	MusicBrainz      bool   `json:"musicBrainz"`
}

func (s *server) getMetadataSettings(w http.ResponseWriter, r *http.Request) {
	st, err := metadata.LoadSettings(r.Context(), s.Store, s.Metadata.Box)
	if err != nil {
		s.internalError(w, "metadata settings", err)
		return
	}
	// The keys themselves are never sent back.
	writeJSON(w, http.StatusOK, metadataSettingsJSON{st.Language, st.Country, st.TMDbKey != "", st.TMDbFromEnv,
		st.OMDbKey != "", st.OMDbFromEnv, st.FanartKey != "", st.FanartFromEnv, !st.MusicBrainzOff})
}

func (s *server) putMetadataSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Language  string  `json:"language"`
		Country   string  `json:"country"`
		TMDbKey   *string `json:"tmdbKey"` // absent: keep; "": remove
		OMDbKey   *string `json:"omdbKey"`
		FanartKey *string `json:"fanartKey"`
		// MusicBrainz: absent keeps the setting.
		MusicBrainz *bool `json:"musicBrainz"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	cur, err := metadata.LoadSettings(ctx, s.Store, s.Metadata.Box)
	if err != nil {
		s.internalError(w, "metadata settings", err)
		return
	}
	next := metadata.Settings{Language: strings.TrimSpace(req.Language), Country: strings.ToUpper(strings.TrimSpace(req.Country)),
		MusicBrainzOff: cur.MusicBrainzOff}
	if req.MusicBrainz != nil {
		next.MusicBrainzOff = !*req.MusicBrainz
	}
	keep := metadata.Keep{TMDb: req.TMDbKey == nil, OMDb: req.OMDbKey == nil, Fanart: req.FanartKey == nil}
	type keyChange struct {
		req     *string
		fromEnv bool
		env     string
		dst     *string
	}
	for _, k := range []keyChange{
		{req.TMDbKey, cur.TMDbFromEnv, "MUNCHER_TMDB_KEY", &next.TMDbKey},
		{req.OMDbKey, cur.OMDbFromEnv, "MUNCHER_OMDB_KEY", &next.OMDbKey},
		{req.FanartKey, cur.FanartFromEnv, "MUNCHER_FANART_KEY", &next.FanartKey},
	} {
		if k.req == nil {
			continue
		}
		if k.fromEnv {
			writeError(w, http.StatusConflict, "key_from_env", "this key is set by "+k.env+" on the server")
			return
		}
		*k.dst = strings.TrimSpace(*k.req)
	}
	if err := next.Validate(); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	newTMDb := !keep.TMDb && next.TMDbKey != "" && next.TMDbKey != cur.TMDbKey
	newOMDb := !keep.OMDb && next.OMDbKey != "" && next.OMDbKey != cur.OMDbKey
	newFanart := !keep.Fanart && next.FanartKey != "" && next.FanartKey != cur.FanartKey
	checks := []struct {
		on      bool
		name    string
		check   func(context.Context) error
		authErr error
	}{
		{newTMDb, "TMDb", metadata.NewTMDb(next.TMDbKey, next.Language, next.Country).Check, metadata.ErrTMDbAuth},
		{newOMDb, "OMDb", metadata.NewOMDb(next.OMDbKey, nil).Check, metadata.ErrOMDbAuth},
		{newFanart, "fanart.tv", metadata.NewFanart(next.FanartKey, nil).Check, metadata.ErrFanartAuth},
	}
	for _, c := range checks {
		if !c.on {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := c.check(cctx)
		cancel()
		switch {
		case errors.Is(err, c.authErr):
			writeError(w, http.StatusUnprocessableEntity, "invalid_key", c.name+" did not accept this key")
			return
		case err != nil:
			s.Log.Warn("checking a provider key", "provider", c.name, "err", err)
			writeError(w, http.StatusBadGateway, "upstream", c.name+" could not be reached to check the key; try again")
			return
		}
	}
	if keep.TMDb {
		next.TMDbKey = cur.TMDbKey
	}
	if err := metadata.SaveSettings(ctx, s.Store, s.Metadata.Box, next, keep); err != nil {
		s.internalError(w, "save metadata settings", err)
		return
	}
	langChanged := next.Language != cur.Language || next.Country != cur.Country
	if newTMDb || newOMDb || newFanart || langChanged {
		// Everything is fetched again with the new key or language.
		libs, err := s.Store.Libraries().List(ctx)
		if err == nil {
			for _, l := range libs {
				if _, err := metadata.QueueLibrary(ctx, s.Runner, metadata.LibraryPayload{LibraryID: l.ID, All: true}); err != nil {
					s.Log.Warn("queue metadata refresh", "library", l.ID, "err", err)
				}
			}
		}
	}
	p := principal(r)
	s.Activity.Add(ctx, p.User.ID, "info", "settings.metadata", "Metadata settings changed by "+p.User.Username, nil)
	s.getMetadataSettings(w, r)
}

// ── admin: editing and matching ──────────────────────────────────────────

func (s *server) metadataError(w http.ResponseWriter, what string, err error) {
	var ve *metadata.ValidationError
	switch {
	case errors.As(err, &ve):
		writeError(w, http.StatusUnprocessableEntity, "invalid", ve.Msg)
	case errors.Is(err, metadata.ErrNoTMDbKey):
		writeError(w, http.StatusConflict, "no_key", "add a TMDb API key in the metadata settings first")
	case errors.Is(err, metadata.ErrTMDbAuth):
		writeError(w, http.StatusConflict, "invalid_key", "TMDb no longer accepts the configured key")
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "not found")
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, "timeout", "TMDb took too long to answer")
	default:
		s.internalError(w, what, err)
	}
}

func (s *server) editItem(w http.ResponseWriter, r *http.Request) {
	var e metadata.Edit
	if !decodeJSON(w, r, &e) {
		return
	}
	for _, f := range e.Unlock {
		if !slices.Contains(domain.EditableFields, f) {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "unknown field "+f)
			return
		}
	}
	if e.Genres != nil {
		if len(*e.Genres) > 30 {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "at most 30 genres")
			return
		}
		clean := []string{}
		for _, g := range *e.Genres {
			g = strings.TrimSpace(g)
			if len([]rune(g)) > 60 {
				writeError(w, http.StatusUnprocessableEntity, "invalid", "genre names are at most 60 characters")
				return
			}
			if g != "" && !slices.Contains(clean, g) {
				clean = append(clean, g)
			}
		}
		e.Genres = &clean
	}
	it, err := s.Metadata.EditItem(r.Context(), r.PathValue("id"), e)
	if err != nil {
		s.metadataError(w, "edit item", err)
		return
	}
	p := principal(r)
	s.Activity.Add(r.Context(), p.User.ID, "info", "item.edited", "Metadata of "+it.Title+" edited by "+p.User.Username,
		map[string]any{"item": it.ID})
	w.WriteHeader(http.StatusNoContent)
}

// matchable returns the item if it is a movie or show.
func (s *server) matchable(w http.ResponseWriter, r *http.Request) *domain.Item {
	it, err := s.Store.Items().Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get item", err)
		return nil
	}
	if it.Kind != domain.ItemMovie && it.Kind != domain.ItemShow {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "only movies and shows are matched; episodes follow their show")
		return nil
	}
	return it
}

func (s *server) matchCandidates(w http.ResponseWriter, r *http.Request) {
	it := s.matchable(w, r)
	if it == nil {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len([]rune(q)) > 200 {
		writeError(w, http.StatusBadRequest, "bad_request", "query too long")
		return
	}
	year := metadata.ParseYear(r.URL.Query().Get("year"))
	if q == "" && year == 0 && it.Year != nil {
		year = *it.Year
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	cands, err := s.Metadata.SearchCandidates(ctx, it, q, year)
	if err != nil {
		s.metadataError(w, "match candidates", err)
		return
	}
	if cands == nil {
		cands = []metadata.Candidate{}
	}
	writeJSON(w, http.StatusOK, cands)
}

var tmdbIDRE = regexp.MustCompile(`^[1-9][0-9]{0,9}$`)

// afterRefresh answers with the item's id, which changes when the item was
// merged into an existing copy of the same title.
func (s *server) afterRefresh(w http.ResponseWriter, r *http.Request, it *domain.Item, tmdbID string) {
	id := it.ID
	if _, err := s.Store.Items().Get(r.Context(), it.ID); errors.Is(err, db.ErrNotFound) && tmdbID != "" {
		if other, err := s.Store.Metadata().FindByExternalID(r.Context(), it.LibraryID, it.Kind, domain.ProviderTMDb, tmdbID, it.ID); err == nil {
			id = other
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id})
}

func (s *server) setMatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TMDbID string `json:"tmdbId"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if !tmdbIDRE.MatchString(req.TMDbID) {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "tmdbId must be a TMDb number")
		return
	}
	it := s.matchable(w, r)
	if it == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	if client, _, err := s.Metadata.Client(ctx); err != nil || client == nil {
		s.metadataError(w, "match", errors.Join(metadata.ErrNoTMDbKey, err))
		return
	}
	if err := s.Metadata.RefreshItem(ctx, it.ID, metadata.Options{MatchTMDb: req.TMDbID}); err != nil {
		s.metadataError(w, "match", err)
		return
	}
	p := principal(r)
	s.Activity.Add(r.Context(), p.User.ID, "info", "item.matched", it.Title+" matched to TMDb "+req.TMDbID+" by "+p.User.Username,
		map[string]any{"item": it.ID, "tmdb": req.TMDbID})
	s.afterRefresh(w, r, it, req.TMDbID)
}

func (s *server) unmatch(w http.ResponseWriter, r *http.Request) {
	it := s.matchable(w, r)
	if it == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	if err := s.Metadata.RefreshItem(ctx, it.ID, metadata.Options{Unmatch: true}); err != nil {
		s.metadataError(w, "unmatch", err)
		return
	}
	p := principal(r)
	s.Activity.Add(r.Context(), p.User.ID, "info", "item.unmatched", it.Title+" unmatched by "+p.User.Username,
		map[string]any{"item": it.ID})
	s.afterRefresh(w, r, it, "")
}

func (s *server) refreshItem(w http.ResponseWriter, r *http.Request) {
	it, err := s.Store.Items().Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get item", err)
		return
	}
	j, err := metadata.QueueItem(r.Context(), s.Runner, metadata.ItemPayload{ItemID: it.ID})
	if err != nil {
		s.internalError(w, "queue refresh", err)
		return
	}
	writeJSON(w, http.StatusAccepted, jobs.View(j))
}

func (s *server) refreshLibraryMetadata(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.Store.Libraries().Get(r.Context(), id); err != nil {
		s.libraryError(w, "get library", err)
		return
	}
	all := r.URL.Query().Get("all") == "true"
	j, err := metadata.QueueLibrary(r.Context(), s.Runner, metadata.LibraryPayload{LibraryID: id, All: all})
	if err != nil {
		s.internalError(w, "queue refresh", err)
		return
	}
	writeJSON(w, http.StatusAccepted, jobs.View(j))
}

// ── admin: artwork choice ────────────────────────────────────────────────

func (s *server) itemImages(w http.ResponseWriter, r *http.Request) {
	it, err := s.Store.Items().Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get item", err)
		return
	}
	list, err := s.Store.Metadata().ItemImages(r.Context(), it.ID)
	if err != nil {
		s.internalError(w, "item images", err)
		return
	}
	type imageJSON struct {
		ID       string `json:"id"`
		Kind     string `json:"kind"`
		Source   string `json:"source"`
		Provider string `json:"provider"`
		Language string `json:"language,omitempty"`
		Width    *int   `json:"width,omitempty"`
		Height   *int   `json:"height,omitempty"`
		Selected bool   `json:"selected"`
	}
	out := make([]imageJSON, len(list))
	for i, m := range list {
		out[i] = imageJSON{m.ID, m.Kind, m.Source, m.Provider, m.Language, m.Width, m.Height, m.Selected}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) selectImage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ImageID string `json:"imageId"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	itemID, kind := r.PathValue("id"), r.PathValue("kind")
	img, err := s.Store.Metadata().GetImage(ctx, req.ImageID)
	if errors.Is(err, db.ErrNotFound) || (err == nil && (img.ItemID != itemID || img.Kind != kind)) {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "that image does not belong to this item and kind")
		return
	}
	if err != nil {
		s.internalError(w, "get image", err)
		return
	}
	err = s.Store.InTx(ctx, func(tx db.Repos) error { return tx.Metadata().SelectImage(ctx, itemID, kind, img.ID) })
	if err != nil {
		s.internalError(w, "select image", err)
		return
	}
	if s.Bus != nil {
		s.Bus.Publish(eventItemUpdated(itemID))
	}
	w.WriteHeader(http.StatusNoContent)
}

func eventItemUpdated(id string) events.Event {
	return events.Event{Type: "item.updated", Data: map[string]any{"id": id}}
}
