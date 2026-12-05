package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/events"
	"muncher/internal/library/naming"
	"muncher/internal/probe"
	"muncher/internal/secrets"
)

// Refresher fetches and applies metadata.
type Refresher struct {
	Store db.Store
	Box   *secrets.Box
	Log   *slog.Logger
	Bus   *events.Bus
	// Announce, if set, is called after a refresh that followed a scan, with
	// the time the scan started (new-title notifications).
	Announce func(ctx context.Context, libraryID string, since time.Time)

	// Cache keeps provider answers (cache.db); optional.
	Cache db.Cache

	mu        sync.Mutex
	client    *TMDb
	clientFor string // settings the cached client was built for
	mb        *MusicBrainz
	al        *AniList
}

// Options change how one refresh behaves.
type Options struct {
	// MatchTMDb forces a match to this TMDb id (an admin's choice).
	MatchTMDb string
	// MatchAniList does the same with an AniList id (anime libraries).
	MatchAniList string
	// Unmatch clears the match and provider metadata, keeping file-based data.
	Unmatch bool
}

// Client returns a TMDb client for the current settings, or nil without a key.
func (r *Refresher) Client(ctx context.Context) (*TMDb, Settings, error) {
	s, err := LoadSettings(ctx, r.Store, r.Box)
	if err != nil {
		return nil, s, err
	}
	if s.TMDbKey == "" {
		return nil, s, nil
	}
	sig := s.TMDbKey + "|" + s.Language + "|" + s.Country
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.client == nil || r.clientFor != sig {
		r.client, r.clientFor = NewTMDb(s.TMDbKey, s.Language, s.Country), sig
		if r.Cache != nil {
			r.client.SetCache(r.Cache)
		}
	}
	return r.client, s, nil
}

// RefreshItem refreshes a movie or show (seasons and episodes refresh with
// their show).
func (r *Refresher) RefreshItem(ctx context.Context, itemID string, opt Options) error {
	it, err := r.Store.Items().Get(ctx, itemID)
	if err != nil {
		return err
	}
	switch it.Kind {
	case domain.ItemSeason, domain.ItemEpisode:
		if it.ShowID == "" {
			return fmt.Errorf("%s %s has no show", it.Kind, it.ID)
		}
		return r.RefreshItem(ctx, it.ShowID, opt)
	case domain.ItemMovie:
		return r.refreshMovie(ctx, it, opt)
	case domain.ItemShow:
		return r.refreshShow(ctx, it, opt)
	case domain.ItemTrack:
		if it.ParentID == "" {
			return nil
		}
		return r.RefreshItem(ctx, it.ParentID, opt)
	case domain.ItemAlbum:
		return r.refreshAlbum(ctx, it, opt)
	case domain.ItemArtist:
		return r.refreshArtist(ctx, it, opt)
	case domain.ItemAudiobook, domain.ItemBook:
		return r.refreshBook(ctx, it, opt)
	}
	return nil
}

// ── locating files ───────────────────────────────────────────────────────

// primaryFile returns the path of an item's first present file ("" if none).
// A Blu-ray folder stands as a file inside it, so its artwork and NFO are
// looked for in the folder, next to BDMV, as Kodi keeps them.
func (r *Refresher) primaryFile(ctx context.Context, itemID string) string {
	p := r.firstFile(ctx, itemID)
	if p != "" && probe.IsDiscFolder(p) {
		return filepath.Join(p, filepath.Base(p)+".bdmv")
	}
	return p
}

func (r *Refresher) firstFile(ctx context.Context, itemID string) string {
	versions, err := r.Store.Media().ListVersions(ctx, itemID)
	if err != nil {
		return ""
	}
	fallback := ""
	for _, v := range versions {
		files, err := r.Store.Media().ListFilesByVersion(ctx, v.ID)
		if err != nil {
			continue
		}
		for _, f := range files {
			if f.MissingSince == nil {
				return f.Path
			}
			if fallback == "" {
				fallback = f.Path
			}
		}
	}
	return fallback
}

func rootOf(roots []string, p string) string {
	best := ""
	for _, root := range roots {
		if strings.HasPrefix(p, strings.TrimSuffix(root, string(filepath.Separator))+string(filepath.Separator)) && len(root) > len(best) {
			best = root
		}
	}
	return best
}

func nfoNextTo(video string) *NFO {
	n, _ := ReadNFO(strings.TrimSuffix(video, filepath.Ext(video)) + ".nfo")
	return n
}

// ── matching ─────────────────────────────────────────────────────────────

func (r *Refresher) resolveTMDb(ctx context.Context, client *TMDb, it *domain.Item, ids map[string]string, nfo *ItemMeta, opt Options, tv bool) (string, error) {
	switch {
	case opt.Unmatch:
		return "", nil
	case opt.MatchTMDb != "":
		return opt.MatchTMDb, nil
	case it.MatchState == domain.MatchManual && ids["tmdb"] != "":
		return ids["tmdb"], nil
	case nfo != nil && nfo.IDs["tmdb"] != "":
		return nfo.IDs["tmdb"], nil
	case ids["tmdb"] != "":
		return ids["tmdb"], nil
	}
	if client == nil {
		return "", nil
	}
	kind := "movie"
	if tv {
		kind = "tv"
	}
	if nfo != nil && nfo.IDs["imdb"] != "" {
		if id, err := client.FindByIMDb(ctx, nfo.IDs["imdb"], kind); err == nil {
			return id, nil
		} else if !errors.Is(err, errNotFound) {
			return "", err
		}
	}
	title, year := it.Title, 0
	if it.Year != nil {
		year = *it.Year
	}
	if nfo != nil && nfo.Title != "" {
		title = nfo.Title
		if nfo.Year > 0 {
			year = nfo.Year
		}
	}
	var c *Candidate
	var err error
	if tv {
		c, err = FindShow(ctx, client, title, year)
	} else {
		c, err = FindMovie(ctx, client, title, year)
	}
	if err != nil || c == nil {
		return "", err
	}
	return c.ID, nil
}

// merge layers the .nfo over the provider: values present in the .nfo win.
func merge(remote, nfo *ItemMeta) *ItemMeta {
	switch {
	case remote == nil && nfo == nil:
		return nil
	case remote == nil:
		c := *nfo
		return &c
	case nfo == nil:
		return remote
	}
	m := *remote
	str := func(dst *string, v string) {
		if strings.TrimSpace(v) != "" {
			*dst = v
		}
	}
	str(&m.Title, nfo.Title)
	str(&m.OriginalTitle, nfo.OriginalTitle)
	str(&m.SortTitle, nfo.SortTitle)
	str(&m.Overview, nfo.Overview)
	str(&m.Tagline, nfo.Tagline)
	str(&m.ReleaseDate, nfo.ReleaseDate)
	str(&m.ContentRating, nfo.ContentRating)
	str(&m.Status, nfo.Status)
	if nfo.Year > 0 {
		m.Year = nfo.Year
	}
	if nfo.RuntimeMin > 0 {
		m.RuntimeMin = nfo.RuntimeMin
	}
	if nfo.Rating > 0 {
		m.Rating = nfo.Rating
	}
	if len(nfo.Genres) > 0 {
		m.Genres = nfo.Genres
	}
	if len(nfo.Studios) > 0 {
		m.Studios = nfo.Studios
	}
	if len(nfo.Countries) > 0 {
		m.Countries = nfo.Countries
	}
	if len(nfo.Credits) > 0 {
		m.Credits = nfo.Credits
	}
	if nfo.Collection != nil && m.Collection == nil {
		m.Collection = nfo.Collection
	}
	m.IDs = map[string]string{}
	for k, v := range remote.IDs {
		m.IDs[k] = v
	}
	for k, v := range nfo.IDs {
		if v != "" {
			m.IDs[k] = v
		}
	}
	return &m
}

// ── applying ─────────────────────────────────────────────────────────────

func lockedSet(raw string) map[string]bool {
	var list []string
	_ = json.Unmarshal([]byte(raw), &list)
	out := map[string]bool{}
	for _, f := range list {
		out[f] = true
	}
	return out
}

// applyFields copies metadata into an item, skipping locked fields.
func applyFields(it *domain.Item, m *ItemMeta) {
	if m == nil {
		return
	}
	locked := lockedSet(it.LockedFields)
	set := func(field string, dst *string, v string) {
		if !locked[field] && strings.TrimSpace(v) != "" {
			*dst = strings.TrimSpace(v)
		}
	}
	titleBefore := it.Title
	set(domain.FieldTitle, &it.Title, m.Title)
	set(domain.FieldOriginalTitle, &it.OriginalTitle, m.OriginalTitle)
	if !locked[domain.FieldSortTitle] {
		switch {
		case m.SortTitle != "":
			it.SortTitle = m.SortTitle
		case it.Title != titleBefore || it.SortTitle == "":
			it.SortTitle = naming.SortTitle(it.Title)
		}
	}
	if !locked[domain.FieldYear] && m.Year > 0 {
		y := m.Year
		it.Year = &y
	}
	set(domain.FieldPremiereDate, &it.PremiereDate, m.ReleaseDate)
	set(domain.FieldOverview, &it.Overview, m.Overview)
	set(domain.FieldTagline, &it.Tagline, m.Tagline)
	set(domain.FieldContentRating, &it.ContentRating, m.ContentRating)
	if m.Rating > 0 {
		r := m.Rating
		it.CommunityRating = &r
	}
	if m.Status != "" {
		it.Status = m.Status
	}
	if m.OriginalLanguage != "" {
		it.OriginalLanguage = m.OriginalLanguage
	}
	// Probed durations are exact; the provider's runtime is only a fallback.
	if it.RuntimeMs == nil && m.RuntimeMin > 0 {
		ms := int64(m.RuntimeMin) * 60_000
		it.RuntimeMs = &ms
	}
}

// imageSet builds the image rows for an item from provider and local art,
// choosing one image per kind: the admin's earlier choice if it is still
// offered, else local artwork, else the best provider image in the
// preferred language. Already downloaded files are reused.
func imageSet(prev []*domain.Image, remote, local []ImageMeta, lang string) (remoteRows, localRows []*domain.Image) {
	prevSel := map[string]string{}
	cached := map[string]string{}
	for _, p := range prev {
		key := p.URL
		if key == "" {
			key = p.Path
		}
		if p.Selected {
			prevSel[p.Kind] = key
		}
		if p.URL != "" && p.Path != "" {
			cached[p.URL] = p.Path
		}
	}
	for i, m := range remote {
		provider := m.Provider
		if provider == "" {
			provider = domain.ProviderTMDb
		}
		img := &domain.Image{Kind: m.Kind, Source: "remote", URL: m.URL, Path: cached[m.URL], Provider: provider,
			Language: m.Language, SortOrder: i}
		if m.Width > 0 {
			w, h := m.Width, m.Height
			img.Width, img.Height = &w, &h
		}
		remoteRows = append(remoteRows, img)
	}
	for i, m := range local {
		localRows = append(localRows, &domain.Image{Kind: m.Kind, Source: "local", Path: m.Path, Provider: domain.ProviderLocal, SortOrder: i})
	}
	kinds := map[string]bool{}
	for _, m := range append(append([]*domain.Image{}, remoteRows...), localRows...) {
		kinds[m.Kind] = true
	}
	for kind := range kinds {
		var cands []*domain.Image
		for _, m := range localRows {
			if m.Kind == kind {
				cands = append(cands, m)
			}
		}
		localCount := len(cands)
		for _, m := range remoteRows {
			if m.Kind == kind {
				cands = append(cands, m)
			}
		}
		chosen := (*domain.Image)(nil)
		if key, ok := prevSel[kind]; ok {
			for _, c := range cands {
				if c.URL == key || (c.URL == "" && c.Path == key) {
					chosen = c
					break
				}
			}
		}
		if chosen == nil && localCount > 0 {
			chosen = cands[0]
		}
		if chosen == nil {
			for _, want := range []string{lang, "en", ""} {
				for _, c := range cands {
					if c.Language == want {
						chosen = c
						break
					}
				}
				if chosen != nil {
					break
				}
			}
		}
		if chosen == nil && len(cands) > 0 {
			chosen = cands[0]
		}
		if chosen != nil {
			chosen.Selected = true
		}
	}
	return remoteRows, localRows
}

// applyPeople stores credits, creating people and their profile pictures.
func applyPeople(ctx context.Context, r db.Repos, itemID string, credits []PersonCredit) error {
	existing, err := r.Metadata().ItemCredits(ctx, itemID)
	if err != nil {
		return err
	}
	hasImage := map[string]string{}
	for _, c := range existing {
		hasImage[c.PersonID] = c.ImageID
	}
	var out []domain.Credit
	seen := map[string]bool{}
	for _, c := range credits {
		if strings.TrimSpace(c.Name) == "" {
			continue
		}
		p, err := r.Metadata().UpsertPerson(ctx, &domain.Person{Name: c.Name, TmdbID: c.TmdbID})
		if err != nil {
			return err
		}
		key := p.ID + "|" + c.Role
		if seen[key] {
			continue
		}
		seen[key] = true
		if c.ProfileURL != "" {
			keep := false
			if id := hasImage[p.ID]; id != "" {
				if img, err := r.Metadata().GetImage(ctx, id); err == nil && img.URL == c.ProfileURL {
					keep = true
				}
			}
			if !keep {
				err := r.Metadata().ReplacePersonImages(ctx, p.ID, []*domain.Image{{Kind: domain.ImageProfile, Source: "remote",
					URL: c.ProfileURL, Provider: c.imageProvider(), Selected: true}})
				if err != nil {
					return err
				}
			}
		}
		out = append(out, domain.Credit{PersonID: p.ID, Role: c.Role, Character: c.Character, Order: c.Order})
	}
	return r.Metadata().SetItemCredits(ctx, itemID, out)
}

func matchState(it *domain.Item, tmdbID string, m *ItemMeta, opt Options) string {
	switch {
	case opt.Unmatch:
		return domain.MatchUnmatched
	case opt.MatchTMDb != "" || opt.MatchAniList != "" ||
		(it.MatchState == domain.MatchManual && (tmdbID != "" || (m != nil && m.IDs[ProviderAniList] != ""))):
		return domain.MatchManual
	case tmdbID != "" || (m != nil && len(m.IDs) > 0):
		return domain.MatchMatched
	}
	return domain.MatchUnmatched
}

// saveTopLevel stores a movie's or show's metadata, ids, tags, people,
// collection and images in one transaction.
func (r *Refresher) saveTopLevel(ctx context.Context, it *domain.Item, m *ItemMeta, local []ImageMeta, tmdbID string, remoteFetched bool, opt Options, lang string) error {
	now := db.Now()
	applyFields(it, m)
	it.MatchState = matchState(it, tmdbID, m, opt)
	wanted := r.wanted(ctx, lang)
	var translations []domain.Translation
	if m != nil {
		translations = keepTranslations(m.Translations, wanted)
	}
	titles := []string{it.Title, it.OriginalTitle}
	for _, t := range translations {
		titles = append(titles, t.Title)
	}
	it.SearchText = naming.SearchText(titles...)
	it.MetadataRefreshedAt, it.UpdatedAt = &now, now
	locked := lockedSet(it.LockedFields)
	return r.Store.InTx(ctx, func(tx db.Repos) error {
		md := tx.Metadata()
		if err := md.UpdateItem(ctx, it); err != nil {
			return err
		}
		ids, err := md.ExternalIDs(ctx, it.ID)
		if err != nil {
			return err
		}
		if opt.Unmatch {
			ids = map[string]string{}
		}
		if m != nil {
			for k, v := range m.IDs {
				if v != "" {
					ids[k] = v
				}
			}
		}
		if tmdbID != "" {
			ids[domain.ProviderTMDb] = tmdbID
		}
		if err := md.SetExternalIDs(ctx, it.ID, ids); err != nil {
			return err
		}
		if opt.Unmatch || (m != nil && remoteFetched) {
			if err := md.SetTranslations(ctx, it.ID, translations); err != nil {
				return err
			}
		}
		if opt.Unmatch {
			if err := md.SetItemCredits(ctx, it.ID, nil); err != nil {
				return err
			}
			for _, kind := range []string{"genre", "studio", "network", "country"} {
				if kind == "genre" && locked[domain.FieldGenres] {
					continue
				}
				if err := md.SetItemTags(ctx, it.ID, kind, nil); err != nil {
					return err
				}
			}
		}
		if m != nil {
			if !locked[domain.FieldGenres] && len(m.Genres) > 0 {
				if err := md.SetItemTags(ctx, it.ID, "genre", m.Genres); err != nil {
					return err
				}
			}
			studioKind := "studio"
			if it.Kind == domain.ItemShow {
				studioKind = "network"
			}
			if len(m.Studios) > 0 {
				if err := md.SetItemTags(ctx, it.ID, studioKind, m.Studios); err != nil {
					return err
				}
			}
			if len(m.Countries) > 0 {
				if err := md.SetItemTags(ctx, it.ID, "country", m.Countries); err != nil {
					return err
				}
			}
			if len(m.Credits) > 0 {
				if err := applyPeople(ctx, tx, it.ID, m.Credits); err != nil {
					return err
				}
			}
		}
		if it.Kind == domain.ItemMovie && (m != nil || opt.Unmatch) {
			if err := r.saveCollection(ctx, tx, it, m); err != nil {
				return err
			}
		}
		var remote []ImageMeta
		if m != nil {
			remote = m.Images
		}
		// The provider's images are kept when it was not asked this time
		// (no key, outage); unmatching drops them.
		return saveImages(ctx, md, it.ID, remote, local, remoteFetched || opt.Unmatch, lang)
	})
}

// saveImages stores an item's images. With fresh provider images both sets
// are replaced; otherwise only local art is (the provider's earlier images
// stay) and the choice per kind is made across old provider images and new
// local ones, so an admin's pick and newly added local art are both honoured.
func saveImages(ctx context.Context, md db.MetadataRepo, itemID string, remote, local []ImageMeta, remoteFetched bool, lang string) error {
	prev, err := md.ItemImages(ctx, itemID)
	if err != nil {
		return err
	}
	if remoteFetched {
		remoteRows, localRows := imageSet(prev, remote, local, lang)
		byProvider := map[string][]*domain.Image{domain.ProviderTMDb: nil, domain.ProviderFanart: nil, domain.ProviderAniList: nil}
		for _, row := range remoteRows {
			byProvider[row.Provider] = append(byProvider[row.Provider], row)
		}
		for _, p := range []string{domain.ProviderTMDb, domain.ProviderFanart, domain.ProviderAniList} {
			if err := md.ReplaceItemImages(ctx, itemID, p, byProvider[p]); err != nil {
				return err
			}
		}
		return md.ReplaceItemImages(ctx, itemID, domain.ProviderLocal, localRows)
	}
	var kept []ImageMeta
	byURL := map[string]*domain.Image{}
	for _, p := range prev {
		if p.Source == "remote" {
			kept = append(kept, ImageMeta{Kind: p.Kind, URL: p.URL, Language: p.Language, Provider: p.Provider})
			byURL[p.URL] = p
		}
	}
	remoteRows, localRows := imageSet(prev, kept, local, lang)
	if err := md.ReplaceItemImages(ctx, itemID, domain.ProviderLocal, localRows); err != nil {
		return err
	}
	for _, l := range localRows {
		if l.Selected {
			if err := md.SelectImage(ctx, itemID, l.Kind, l.ID); err != nil {
				return err
			}
		}
	}
	for _, rr := range remoteRows {
		if old := byURL[rr.URL]; rr.Selected && old != nil && !old.Selected {
			if err := md.SelectImage(ctx, itemID, rr.Kind, old.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *Refresher) saveCollection(ctx context.Context, tx db.Repos, it *domain.Item, m *ItemMeta) error {
	md := tx.Metadata()
	if m == nil || m.Collection == nil || m.Collection.Name == "" {
		if err := md.SetItemCollections(ctx, it.ID, nil); err != nil {
			return err
		}
		_, err := md.DeleteEmptyCollections(ctx)
		return err
	}
	key := m.Collection.TmdbID
	if key == "" {
		key = "name:" + naming.Fold(m.Collection.Name)
	}
	c, err := md.UpsertCollection(ctx, &domain.Collection{LibraryID: it.LibraryID, Title: m.Collection.Name,
		Overview: m.Collection.Overview, TmdbID: key})
	if err != nil {
		return err
	}
	if err := md.SetItemCollections(ctx, it.ID, []string{c.ID}); err != nil {
		return err
	}
	var imgs []*domain.Image
	if m.Collection.PosterURL != "" {
		imgs = append(imgs, &domain.Image{Kind: domain.ImagePoster, Source: "remote", URL: m.Collection.PosterURL, Provider: domain.ProviderTMDb, Selected: true})
	}
	if m.Collection.BackdropURL != "" {
		imgs = append(imgs, &domain.Image{Kind: domain.ImageBackdrop, Source: "remote", URL: m.Collection.BackdropURL, Provider: domain.ProviderTMDb, Selected: true})
	}
	if len(imgs) > 0 {
		if err := md.ReplaceCollectionImages(ctx, c.ID, imgs); err != nil {
			return err
		}
	}
	_, err = md.DeleteEmptyCollections(ctx)
	return err
}

// resetFromFileName undoes a (wrong) match: title and year go back to what
// the file name says and provider-supplied details are cleared, except
// fields an admin locked.
func resetFromFileName(it *domain.Item, title string, year int) {
	locked := lockedSet(it.LockedFields)
	clear := func(field string, dst *string, v string) {
		if !locked[field] {
			*dst = v
		}
	}
	clear(domain.FieldTitle, &it.Title, title)
	clear(domain.FieldOriginalTitle, &it.OriginalTitle, "")
	clear(domain.FieldOverview, &it.Overview, "")
	clear(domain.FieldTagline, &it.Tagline, "")
	clear(domain.FieldContentRating, &it.ContentRating, "")
	clear(domain.FieldPremiereDate, &it.PremiereDate, "")
	if !locked[domain.FieldSortTitle] {
		it.SortTitle = naming.SortTitle(it.Title)
	}
	if !locked[domain.FieldYear] {
		it.Year = nil
		if year > 0 {
			it.Year = &year
		}
	}
	it.CommunityRating, it.Status, it.OriginalLanguage = nil, "", ""
}

// ── movies ───────────────────────────────────────────────────────────────

func (r *Refresher) refreshMovie(ctx context.Context, it *domain.Item, opt Options) error {
	lib, err := r.Store.Libraries().Get(ctx, it.LibraryID)
	if err != nil {
		return err
	}
	var nfo *ItemMeta
	var local []ImageMeta
	if video := r.primaryFile(ctx, it.ID); video != "" {
		root := rootOf(lib.Paths, video)
		if opt.Unmatch && root != "" {
			if rel, err := filepath.Rel(root, video); err == nil {
				if pm, ok := naming.ParseMovie(filepath.ToSlash(rel)); ok {
					resetFromFileName(it, pm.Title, pm.Year)
				}
			}
		}
		ownFolder := root != "" && filepath.Dir(video) != filepath.Clean(root)
		n := nfoNextTo(video)
		if n == nil && ownFolder {
			n, _ = ReadNFO(filepath.Join(filepath.Dir(video), "movie.nfo"))
		}
		if n != nil {
			nfo = n.Meta
		}
		local = MovieArtwork(video, ownFolder)
	}
	ids, err := r.Store.Metadata().ExternalIDs(ctx, it.ID)
	if err != nil {
		return err
	}
	client, settings, err := r.Client(ctx)
	if err != nil {
		return err
	}
	var remote *ItemMeta
	tmdbID := ""
	if lib.Kind == domain.LibraryAnime {
		if remote, _, err = r.animeMeta(ctx, it, ids, nfo, opt, client, settings, AnimeTitlesOf(lib)); err != nil {
			return err
		}
	} else {
		if tmdbID, err = r.resolveTMDb(ctx, client, it, ids, nfo, opt, false); err != nil {
			return err
		}
		if client != nil && tmdbID != "" {
			remote, err = client.Movie(ctx, tmdbID)
			if errors.Is(err, errNotFound) {
				r.Log.Warn("TMDb no longer has this movie; keeping file-based data", "item", it.ID, "tmdb", tmdbID)
				tmdbID, remote = "", nil
			} else if err != nil {
				return err
			}
		}
		r.addFanart(ctx, it, remote, settings)
	}
	if err := r.saveTopLevel(ctx, it, merge(remote, nfo), local, tmdbID, remote != nil, opt, settings.LanguageCode()); err != nil {
		return err
	}
	if remote != nil {
		r.saveRatings(ctx, it.ID, settings)
	}
	if tmdbID != "" {
		if err := r.mergeDuplicate(ctx, it, tmdbID); err != nil {
			return err
		}
	}
	r.publish(it.ID)
	return nil
}

// mergeDuplicate folds two movies with the same TMDb id (two folders of one
// film) into one item: the older survives, the newer one's versions and
// watch state move to it, and nothing is lost. Which of the two is being
// refreshed does not matter.
func (r *Refresher) mergeDuplicate(ctx context.Context, it *domain.Item, tmdbID string) error {
	other, err := r.Store.Metadata().FindByExternalID(ctx, it.LibraryID, it.Kind, domain.ProviderTMDb, tmdbID, it.ID)
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	o, err := r.Store.Items().Get(ctx, other)
	if err != nil {
		return err
	}
	keep, drop := o, it
	if it.AddedAt.Before(o.AddedAt) || (it.AddedAt.Equal(o.AddedAt) && it.ID < o.ID) {
		keep, drop = it, o
	}
	r.Log.Info("merging duplicate titles", "from", drop.ID, "into", keep.ID, "tmdb", tmdbID)
	err = r.Store.InTx(ctx, func(tx db.Repos) error {
		if err := tx.Metadata().MoveVersions(ctx, drop.ID, keep.ID); err != nil {
			return err
		}
		if err := tx.UserData().Copy(ctx, drop.ID, keep.ID); err != nil {
			return err
		}
		return tx.Items().Delete(ctx, drop.ID)
	})
	if err != nil {
		return err
	}
	if err := r.Store.Items().RefreshAvailability(ctx, it.LibraryID); err != nil {
		return err
	}
	r.publish(keep.ID)
	return nil
}

// ── shows ────────────────────────────────────────────────────────────────

func (r *Refresher) refreshShow(ctx context.Context, show *domain.Item, opt Options) error {
	lib, err := r.Store.Libraries().Get(ctx, show.LibraryID)
	if err != nil {
		return err
	}
	episodes, err := r.Store.Metadata().ShowEpisodes(ctx, show.ID)
	if err != nil {
		return err
	}
	// The show folder is the first folder under the library root.
	showDir := ""
	epFiles := map[string]string{}
	for _, ep := range episodes {
		f := r.primaryFile(ctx, ep.ID)
		epFiles[ep.ID] = f
		if showDir == "" && f != "" {
			if root := rootOf(lib.Paths, f); root != "" {
				rel, err := filepath.Rel(root, f)
				if err == nil && strings.Contains(filepath.ToSlash(rel), "/") {
					showDir = filepath.Join(root, strings.Split(filepath.ToSlash(rel), "/")[0])
				}
				if err == nil && opt.Unmatch {
					if pe, ok := naming.ParseEpisode(filepath.ToSlash(rel)); ok {
						resetFromFileName(show, pe.ShowTitle, pe.ShowYear)
					}
				}
			}
		}
	}
	var nfo *ItemMeta
	var local []ImageMeta
	if showDir != "" {
		if n, _ := ReadNFO(filepath.Join(showDir, "tvshow.nfo")); n != nil {
			nfo = n.Meta
		}
		local = ShowArtwork(showDir)
	}
	ids, err := r.Store.Metadata().ExternalIDs(ctx, show.ID)
	if err != nil {
		return err
	}
	client, settings, err := r.Client(ctx)
	if err != nil {
		return err
	}
	var remote *ItemMeta
	tmdbID := ""
	// seasonMeta gives a season's details from the provider, nil when unknown;
	// seasonIn the same in another language (TMDb shows only).
	var seasonMeta func(n int) *SeasonMeta
	var seasonIn func(n int, code string) *SeasonMeta
	if lib.Kind == domain.LibraryAnime {
		var match *animeMatch
		if remote, match, err = r.animeMeta(ctx, show, ids, nfo, opt, client, settings, AnimeTitlesOf(lib)); err != nil {
			return err
		}
		seasonMeta = func(n int) *SeasonMeta { return match.season(ctx, n) }
	} else {
		if tmdbID, err = r.resolveTMDb(ctx, client, show, ids, nfo, opt, true); err != nil {
			return err
		}
		if client != nil && tmdbID != "" {
			remote, err = client.Show(ctx, tmdbID)
			if errors.Is(err, errNotFound) {
				tmdbID, remote = "", nil
			} else if err != nil {
				return err
			}
		}
		r.addFanart(ctx, show, remote, settings)
		if remote != nil {
			seasonIn = func(n int, code string) *SeasonMeta {
				sm, err := client.SeasonIn(ctx, tmdbID, n, code)
				if err != nil && !errors.Is(err, errNotFound) {
					r.Log.Warn("season in another language", "show", show.Title, "season", n, "language", code, "err", err)
				}
				return sm
			}
		}
		seasonMeta = func(n int) *SeasonMeta {
			if remote == nil {
				return nil
			}
			sm, err := client.Season(ctx, tmdbID, n)
			if err != nil && !errors.Is(err, errNotFound) {
				r.Log.Warn("season details unavailable", "show", show.Title, "season", n, "err", err)
			}
			return sm
		}
	}
	if err := r.saveTopLevel(ctx, show, merge(remote, nfo), local, tmdbID, remote != nil, opt, settings.LanguageCode()); err != nil {
		return err
	}
	if remote != nil {
		r.saveRatings(ctx, show.ID, settings)
	}
	seasons, err := r.Store.Metadata().Children(ctx, show.ID)
	if err != nil {
		return err
	}
	for _, season := range seasons {
		if err := ctx.Err(); err != nil {
			return err
		}
		if season.IndexNumber == nil {
			continue
		}
		sm := seasonMeta(*season.IndexNumber)
		eps, err := r.Store.Metadata().Children(ctx, season.ID)
		if err != nil {
			return err
		}
		seasonDir := ""
		for _, ep := range eps {
			if f := epFiles[ep.ID]; f != "" && filepath.Dir(f) != showDir {
				seasonDir = filepath.Dir(f)
				break
			}
		}
		if err := r.saveSeason(ctx, season, sm, showDir, seasonDir, remote != nil || opt.Unmatch, settings.LanguageCode()); err != nil {
			return err
		}
		for _, ep := range eps {
			if err := r.saveEpisode(ctx, ep, sm, epFiles[ep.ID], remote != nil || opt.Unmatch, settings.LanguageCode()); err != nil {
				return err
			}
		}
		if seasonIn != nil || opt.Unmatch {
			per := map[string]*SeasonMeta{}
			if seasonIn != nil {
				for _, code := range r.wanted(ctx, settings.LanguageCode()) {
					if tsm := seasonIn(*season.IndexNumber, code); tsm != nil {
						per[code] = tsm
					}
				}
			}
			if err := r.saveSeasonTranslations(ctx, season, eps, per); err != nil {
				return err
			}
		}
	}
	r.publish(show.ID)
	return nil
}

// saveSeasonTranslations stores a season's name and description, and its
// episodes' titles and descriptions, in the other languages kept.
func (r *Refresher) saveSeasonTranslations(ctx context.Context, season *domain.Item, eps []*domain.Item, per map[string]*SeasonMeta) error {
	return r.Store.InTx(ctx, func(tx db.Repos) error {
		var st []domain.Translation
		for code, sm := range per {
			if sm.Name != "" || sm.Overview != "" {
				st = append(st, domain.Translation{Language: code, Title: sm.Name, Overview: sm.Overview})
			}
		}
		if err := tx.Metadata().SetTranslations(ctx, season.ID, st); err != nil {
			return err
		}
		for _, ep := range eps {
			var et []domain.Translation
			if ep.IndexNumber != nil {
				for code, sm := range per {
					for _, e := range sm.Episodes {
						if e.Episode == *ep.IndexNumber && (e.Title != "" || e.Overview != "") {
							et = append(et, domain.Translation{Language: code, Title: e.Title, Overview: e.Overview})
						}
					}
				}
			}
			if err := tx.Metadata().SetTranslations(ctx, ep.ID, et); err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *Refresher) saveSeason(ctx context.Context, season *domain.Item, sm *SeasonMeta, showDir, seasonDir string, remoteFetched bool, lang string) error {
	n := *season.IndexNumber
	var m *ItemMeta
	var remoteImgs []ImageMeta
	if sm != nil {
		m = &ItemMeta{Title: sm.Name, Overview: sm.Overview, ReleaseDate: sm.AirDate}
		if sm.PosterURL != "" {
			remoteImgs = append(remoteImgs, ImageMeta{Kind: "poster", URL: sm.PosterURL, Provider: sm.PosterProvider})
		}
	}
	var local []ImageMeta
	if showDir != "" {
		if p := SeasonPoster(showDir, seasonDir, n); p != "" {
			local = append(local, ImageMeta{Kind: "poster", Path: p})
		}
	}
	now := db.Now()
	applyFields(season, m)
	season.SortTitle = fmt.Sprintf("%06d", n) // seasons always sort by number
	season.SearchText = ""                    // seasons are not search results
	season.MetadataRefreshedAt, season.UpdatedAt = &now, now
	return r.Store.InTx(ctx, func(tx db.Repos) error {
		if err := tx.Metadata().UpdateItem(ctx, season); err != nil {
			return err
		}
		return saveImages(ctx, tx.Metadata(), season.ID, remoteImgs, local, remoteFetched, lang)
	})
}

func (r *Refresher) saveEpisode(ctx context.Context, ep *domain.Item, sm *SeasonMeta, video string, remoteFetched bool, lang string) error {
	var remote *EpisodeMeta
	var extra []string // titles of further episodes in a multi-episode file
	if sm != nil && ep.IndexNumber != nil {
		last := *ep.IndexNumber
		if ep.IndexNumberEnd != nil {
			last = *ep.IndexNumberEnd
		}
		for i := range sm.Episodes {
			e := &sm.Episodes[i]
			switch {
			case e.Episode == *ep.IndexNumber:
				remote = e
			case e.Episode > *ep.IndexNumber && e.Episode <= last:
				extra = append(extra, e.Title)
			}
		}
	}
	var nfoEp *EpisodeMeta
	var local []ImageMeta
	if video != "" {
		if n := nfoNextTo(video); n != nil && n.Episode != nil {
			nfoEp = n.Episode
		}
		if p := EpisodeThumb(video); p != "" {
			local = append(local, ImageMeta{Kind: domain.ImageStill, Path: p})
		}
	}
	var m *ItemMeta
	var credits []PersonCredit
	var remoteImgs []ImageMeta
	if remote != nil {
		title := remote.Title
		if len(extra) > 0 && title != "" {
			title = strings.Join(append([]string{title}, extra...), " / ")
		}
		m = &ItemMeta{Title: title, Overview: remote.Overview, ReleaseDate: remote.AirDate, RuntimeMin: remote.RuntimeMin, Rating: remote.Rating}
		credits = remote.Credits
		if remote.StillURL != "" {
			remoteImgs = append(remoteImgs, ImageMeta{Kind: domain.ImageStill, URL: remote.StillURL})
		}
	}
	if nfoEp != nil {
		m = merge(m, &ItemMeta{Title: nfoEp.Title, Overview: nfoEp.Overview, ReleaseDate: nfoEp.AirDate,
			RuntimeMin: nfoEp.RuntimeMin, Rating: nfoEp.Rating})
		if len(nfoEp.Credits) > 0 {
			credits = nfoEp.Credits
		}
	}
	now := db.Now()
	applyFields(ep, m)
	if ep.IndexNumber != nil {
		ep.SortTitle = fmt.Sprintf("%06d %s", *ep.IndexNumber, ep.PremiereDate)
	}
	ep.SearchText = naming.SearchText(ep.Title)
	ep.MetadataRefreshedAt, ep.UpdatedAt = &now, now
	return r.Store.InTx(ctx, func(tx db.Repos) error {
		if err := tx.Metadata().UpdateItem(ctx, ep); err != nil {
			return err
		}
		if len(credits) > 0 {
			if err := applyPeople(ctx, tx, ep.ID, credits); err != nil {
				return err
			}
		}
		return saveImages(ctx, tx.Metadata(), ep.ID, remoteImgs, local, remoteFetched, lang)
	})
}

func (r *Refresher) publish(itemID string) {
	if r.Bus != nil {
		r.Bus.Publish(events.Event{Type: "item.updated", Data: map[string]any{"id": itemID}})
	}
}

// ── editing ──────────────────────────────────────────────────────────────

// Edit is an admin's change to an item. Set fields are stored and locked so
// refreshes leave them alone; Unlock releases fields back to the providers.
type Edit struct {
	Title         *string   `json:"title"`
	SortTitle     *string   `json:"sortTitle"`
	OriginalTitle *string   `json:"originalTitle"`
	Year          *int      `json:"year"`
	Overview      *string   `json:"overview"`
	Tagline       *string   `json:"tagline"`
	ContentRating *string   `json:"contentRating"`
	PremiereDate  *string   `json:"premiereDate"`
	Genres        *[]string `json:"genres"`
	Unlock        []string  `json:"unlock"`
}

// ValidationError is a problem with an edit.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// EditItem applies an edit.
func (r *Refresher) EditItem(ctx context.Context, itemID string, e Edit) (*domain.Item, error) {
	it, err := r.Store.Items().Get(ctx, itemID)
	if err != nil {
		return nil, err
	}
	locked := lockedSet(it.LockedFields)
	str := func(field string, dst *string, v *string, required bool, maxLen int) error {
		if v == nil {
			return nil
		}
		s := strings.TrimSpace(*v)
		if required && s == "" {
			return &ValidationError{field + " cannot be empty"}
		}
		if len([]rune(s)) > maxLen {
			return &ValidationError{fmt.Sprintf("%s is longer than %d characters", field, maxLen)}
		}
		*dst = s
		locked[field] = true
		return nil
	}
	for _, f := range []error{
		str(domain.FieldTitle, &it.Title, e.Title, true, 300),
		str(domain.FieldSortTitle, &it.SortTitle, e.SortTitle, false, 300),
		str(domain.FieldOriginalTitle, &it.OriginalTitle, e.OriginalTitle, false, 300),
		str(domain.FieldOverview, &it.Overview, e.Overview, false, 10000),
		str(domain.FieldTagline, &it.Tagline, e.Tagline, false, 500),
		str(domain.FieldContentRating, &it.ContentRating, e.ContentRating, false, 20),
		str(domain.FieldPremiereDate, &it.PremiereDate, e.PremiereDate, false, 10),
	} {
		if f != nil {
			return nil, f
		}
	}
	if e.PremiereDate != nil && it.PremiereDate != "" && dateOnly(it.PremiereDate) == "" {
		return nil, &ValidationError{"premiere date must be YYYY-MM-DD"}
	}
	if e.Year != nil {
		if *e.Year < 1870 || *e.Year > time.Now().Year()+10 {
			return nil, &ValidationError{"year out of range"}
		}
		y := *e.Year
		it.Year = &y
		locked[domain.FieldYear] = true
	}
	if e.Title != nil && e.SortTitle == nil && !lockedSet(it.LockedFields)[domain.FieldSortTitle] {
		it.SortTitle = naming.SortTitle(it.Title)
	}
	if e.Genres != nil {
		locked[domain.FieldGenres] = true
	}
	for _, f := range e.Unlock {
		delete(locked, f)
	}
	list := make([]string, 0, len(locked))
	for _, f := range domain.EditableFields {
		if locked[f] {
			list = append(list, f)
		}
	}
	raw, _ := json.Marshal(list)
	it.LockedFields = string(raw)
	it.SearchText = naming.SearchText(it.Title, it.OriginalTitle)
	it.UpdatedAt = db.Now()
	if it.Kind == domain.ItemSeason {
		it.SearchText = ""
	}
	err = r.Store.InTx(ctx, func(tx db.Repos) error {
		if err := tx.Metadata().UpdateItem(ctx, it); err != nil {
			return err
		}
		if e.Genres != nil {
			return tx.Metadata().SetItemTags(ctx, it.ID, "genre", *e.Genres)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	r.publish(it.ID)
	return it, nil
}

// SearchCandidates lists provider matches for an admin choosing by hand.
func (r *Refresher) SearchCandidates(ctx context.Context, it *domain.Item, query string, year int) ([]Candidate, error) {
	if strings.TrimSpace(query) == "" {
		query = it.Title
	}
	if lib, err := r.Store.Libraries().Get(ctx, it.LibraryID); err == nil && lib.Kind == domain.LibraryAnime {
		cands, err := r.aniList().Search(ctx, query, it.Kind == domain.ItemMovie)
		if err != nil {
			return nil, err
		}
		for i := range cands {
			cands[i].Score = Score(cands[i], query, year)
		}
		sortCandidates(cands)
		return cands, nil
	}
	client, _, err := r.Client(ctx)
	if err != nil {
		return nil, err
	}
	if client == nil {
		return nil, ErrNoTMDbKey
	}
	var cands []Candidate
	if it.Kind == domain.ItemShow {
		q, _ := splitCountryHint(query)
		cands, err = client.SearchShows(ctx, q, year)
	} else {
		cands, err = client.SearchMovies(ctx, query, year)
	}
	if err != nil {
		return nil, err
	}
	for i := range cands {
		cands[i].Score = Score(cands[i], query, year)
	}
	sortCandidates(cands)
	if len(cands) > 20 {
		cands = cands[:20]
	}
	return cands, nil
}

func sortCandidates(c []Candidate) {
	for i := 1; i < len(c); i++ {
		for j := i; j > 0 && c[j].Score > c[j-1].Score; j-- {
			c[j], c[j-1] = c[j-1], c[j]
		}
	}
}

// ParseYear reads an optional year query parameter.
func ParseYear(s string) int {
	y, _ := strconv.Atoi(s)
	if y < 1870 || y > 2200 {
		return 0
	}
	return y
}

// ── episode guide and bulk edits ─────────────────────────────────────────

// Aired lists, per season, the episodes of a TMDb show that had aired by
// before (for the missing-episodes report).
func (r *Refresher) Aired(ctx context.Context, tmdbID string, before time.Time) (map[int][]int, error) {
	guide, err := r.AiredGuide(ctx, tmdbID, before)
	if err != nil {
		return nil, err
	}
	out := make(map[int][]int, len(guide))
	for s, eps := range guide {
		for _, e := range eps {
			out[s] = append(out[s], e.Number)
		}
	}
	return out, nil
}

// AiredEpisode is an episode TMDb lists as aired.
type AiredEpisode struct {
	Number  int    `json:"number"`
	Title   string `json:"title,omitempty"`
	AirDate string `json:"airDate,omitempty"`
}

// AiredGuide lists, per season, the episodes of a TMDb show that had aired
// by before, with their names (for missing episodes on show pages).
func (r *Refresher) AiredGuide(ctx context.Context, tmdbID string, before time.Time) (map[int][]AiredEpisode, error) {
	client, _, err := r.Client(ctx)
	if err != nil {
		return nil, err
	}
	if client == nil {
		return nil, ErrNoTMDbKey
	}
	show, err := client.Show(ctx, tmdbID)
	if err != nil {
		return nil, err
	}
	cutoff := before.Format("2006-01-02")
	out := map[int][]AiredEpisode{}
	for _, s := range show.Seasons {
		season, err := client.Season(ctx, tmdbID, s.Number)
		if err != nil {
			if errors.Is(err, errNotFound) {
				continue
			}
			return nil, err
		}
		for _, e := range season.Episodes {
			if e.AirDate != "" && e.AirDate <= cutoff {
				title := e.Title
				if genericName(title, e.Episode) {
					title = "" // "Episode 5" says nothing the number does not
				}
				out[s.Number] = append(out[s.Number], AiredEpisode{Number: e.Episode, Title: title, AirDate: e.AirDate})
			}
		}
	}
	return out, nil
}

// BulkChange is one edit applied to many items.
type BulkChange struct {
	AddGenres     []string `json:"addGenres"`
	RemoveGenres  []string `json:"removeGenres"`
	ContentRating *string  `json:"contentRating"`
	Unlock        []string `json:"unlock"`
}

// BulkEdit applies a change to each item; edited fields are locked as with
// single edits.
func (r *Refresher) BulkEdit(ctx context.Context, ids []string, c BulkChange) (int, error) {
	n := 0
	for _, id := range ids {
		e := Edit{ContentRating: c.ContentRating, Unlock: c.Unlock}
		if len(c.AddGenres) > 0 || len(c.RemoveGenres) > 0 {
			tags, err := r.Store.Metadata().ItemTags(ctx, id)
			if err != nil {
				return n, err
			}
			var genres []string
			for _, t := range tags {
				if t.Kind == "genre" && !containsFold(c.RemoveGenres, t.Name) {
					genres = append(genres, t.Name)
				}
			}
			for _, g := range c.AddGenres {
				if g = strings.TrimSpace(g); g != "" && !containsFold(genres, g) {
					genres = append(genres, g)
				}
			}
			if genres == nil {
				genres = []string{}
			}
			e.Genres = &genres
		}
		if _, err := r.EditItem(ctx, id, e); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}
