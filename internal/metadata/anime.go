package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"muncher/internal/domain"
)

// Anime libraries get their details from AniList. When a TMDb key is set,
// TMDb adds what AniList does not have: backdrops, logos, the age rating
// and episode titles and pictures.

// AnimeTitlesOf reads which names an anime library shows.
func AnimeTitlesOf(lib *domain.Library) AnimeTitles {
	var s struct {
		AnimeTitles AnimeTitles `json:"animeTitles"`
	}
	_ = json.Unmarshal([]byte(lib.Settings), &s)
	if s.AnimeTitles == AnimeTitlesRomaji {
		return AnimeTitlesRomaji
	}
	return AnimeTitlesEnglish
}

// SetAnimeTitles stores which names an anime library shows, keeping the
// library's other settings.
func SetAnimeTitles(lib *domain.Library, v AnimeTitles) error {
	if v != AnimeTitlesEnglish && v != AnimeTitlesRomaji {
		return &ValidationError{Msg: `anime titles must be "english" or "romaji"`}
	}
	settings := map[string]any{}
	_ = json.Unmarshal([]byte(lib.Settings), &settings)
	settings["animeTitles"] = string(v)
	raw, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	lib.Settings = string(raw)
	return nil
}

func (r *Refresher) aniList() *AniList {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.al == nil {
		r.al = NewAniList(r.Cache)
	}
	return r.al
}

// animeMatch is an anime's AniList entry, and its TMDb counterpart when one
// was found; it hands out season details on demand.
type animeMatch struct {
	r      *Refresher
	pref   AnimeTitles
	first  *alMedia
	chain  map[int]*alMedia // season number → entry, following sequels
	tmdb   *TMDb
	tmdbID string
	show   *domain.Item
}

// animeMeta finds a movie's or show's AniList entry and turns it into
// metadata, with TMDb's extras when a key is set. Nil metadata means no
// match (the files' own details stay).
func (r *Refresher) animeMeta(ctx context.Context, it *domain.Item, ids map[string]string, nfo *ItemMeta, opt Options,
	client *TMDb, settings Settings, pref AnimeTitles) (*ItemMeta, *animeMatch, error) {
	if opt.Unmatch {
		return nil, nil, nil
	}
	movie := it.Kind == domain.ItemMovie
	al := r.aniList()
	id := ""
	switch {
	case opt.MatchAniList != "":
		id = opt.MatchAniList
	case nfo != nil && nfo.IDs[ProviderAniList] != "":
		id = nfo.IDs[ProviderAniList]
	case ids[ProviderAniList] != "":
		id = ids[ProviderAniList]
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
	if id == "" {
		c, err := al.Find(ctx, title, year, movie)
		if err != nil {
			return nil, nil, err
		}
		if c == nil {
			return nil, nil, nil
		}
		id = c.ID
	}
	media, err := al.Media(ctx, id)
	if errors.Is(err, errNotFound) {
		r.Log.Warn("AniList no longer has this anime; keeping file-based data", "item", it.ID, "anilist", id)
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	meta := media.ItemMeta(pref)
	match := &animeMatch{r: r, pref: pref, first: media, chain: map[int]*alMedia{1: media}, show: it}

	// TMDb's extras, matched by an earlier TMDb id or by the English, then
	// the romaji, name.
	if client != nil {
		tmdbID := ids[domain.ProviderTMDb]
		if nfo != nil && nfo.IDs[domain.ProviderTMDb] != "" {
			tmdbID = nfo.IDs[domain.ProviderTMDb]
		}
		for _, name := range []string{media.Title.English, media.Title.Romaji, title} {
			if tmdbID != "" || name == "" {
				break
			}
			var c *Candidate
			if movie {
				c, err = FindMovie(ctx, client, name, media.StartDate.year())
			} else {
				c, err = FindShow(ctx, client, name, media.StartDate.year())
			}
			if err != nil {
				r.Log.Warn("TMDb lookup for an anime", "item", it.ID, "err", err)
				break
			}
			if c != nil {
				tmdbID = c.ID
			}
		}
		if tmdbID != "" {
			var tm *ItemMeta
			if movie {
				tm, err = client.Movie(ctx, tmdbID)
			} else {
				tm, err = client.Show(ctx, tmdbID)
			}
			if err == nil && tm != nil {
				addTMDbExtras(meta, tm)
				match.tmdb, match.tmdbID = client, tmdbID
			} else if err != nil && !errors.Is(err, errNotFound) {
				r.Log.Warn("TMDb details for an anime", "item", it.ID, "err", err)
			}
		}
	}
	r.addFanart(ctx, it, meta, settings)
	return meta, match, nil
}

// addTMDbExtras adds TMDb's pictures and facts that AniList lacks; AniList's
// own title, description, genres, poster and cast stay.
func addTMDbExtras(meta, tm *ItemMeta) {
	for k, v := range tm.IDs {
		if v != "" && meta.IDs[k] == "" {
			meta.IDs[k] = v
		}
	}
	if meta.ContentRating == "" {
		meta.ContentRating = tm.ContentRating
	}
	if len(meta.Countries) == 0 {
		meta.Countries = tm.Countries
	}
	if meta.Tagline == "" {
		meta.Tagline = tm.Tagline
	}
	for code, t := range tm.Translations {
		if meta.Translations == nil {
			meta.Translations = map[string]domain.Translation{}
		}
		t.Title = ""
		if t.Overview != "" || t.Tagline != "" {
			meta.Translations[code] = t
		}
	}
	for _, im := range tm.Images {
		switch im.Kind {
		case "backdrop", "logo", "thumb":
			meta.Images = append(meta.Images, im)
		}
	}
}

// season returns season n's details: AniList's entry for that season (its
// overview, air date, poster and the episode titles AniList knows), with
// TMDb's episode titles, overviews and pictures where AniList has none.
func (m *animeMatch) season(ctx context.Context, n int) *SeasonMeta {
	if m == nil {
		return nil
	}
	var sm *SeasonMeta
	if n >= 1 {
		if entry := m.entry(ctx, n); entry != nil {
			sm = entry.SeasonMeta(n, m.pref)
			sm.Name = "" // seasons keep their "Season 2" names; AniList's are whole titles
		}
	}
	if m.tmdb != nil {
		tsm, err := m.tmdb.Season(ctx, m.tmdbID, n)
		switch {
		case err == nil && tsm != nil:
			sm = mergeSeasons(sm, tsm)
		case err != nil && !errors.Is(err, errNotFound):
			m.r.Log.Warn("TMDb season of an anime", "show", m.show.Title, "season", n, "err", err)
		}
	}
	return sm
}

// entry follows the sequel chain from the first season to season n.
func (m *animeMatch) entry(ctx context.Context, n int) *alMedia {
	if e, ok := m.chain[n]; ok {
		return e
	}
	prev := m.entry(ctx, n-1)
	if prev == nil {
		m.chain[n] = nil
		return nil
	}
	e, err := nextSeason(ctx, m.r.aniList(), prev)
	if err != nil {
		if !errors.Is(err, errNotFound) {
			m.r.Log.Warn("AniList season", "show", m.show.Title, "season", n, "err", err)
		}
		e = nil
	}
	m.chain[n] = e
	return e
}

// nextSeason is the series entry after prev: its sequel, or when that is a
// film or special between two seasons ("Demon Slayer" season 1, the Mugen
// Train film, then the next series), the series after it. Nil when there is
// none.
func nextSeason(ctx context.Context, al *AniList, prev *alMedia) (*alMedia, error) {
	if next := prev.Sequel(); next != nil {
		return al.Media(ctx, strconv.Itoa(next.ID))
	}
	cur := prev
	for hop := 0; hop < 2; hop++ {
		between := cur.SequelAny()
		if between == nil {
			return nil, nil
		}
		m, err := al.Media(ctx, strconv.Itoa(between.ID))
		if err != nil || m == nil {
			return nil, err
		}
		if next := m.Sequel(); next != nil {
			return al.Media(ctx, strconv.Itoa(next.ID))
		}
		cur = m
	}
	return nil, nil
}

// mergeSeasons layers TMDb's season under AniList's: AniList's overview and
// poster stay, TMDb fills the season name and every episode detail AniList
// does not have.
func mergeSeasons(al, tm *SeasonMeta) *SeasonMeta {
	if al == nil {
		return tm
	}
	if al.Name == "" {
		al.Name = tm.Name
	}
	if al.Overview == "" {
		al.Overview = tm.Overview
	}
	if al.AirDate == "" {
		al.AirDate = tm.AirDate
	}
	if al.PosterURL == "" {
		al.PosterURL, al.PosterProvider = tm.PosterURL, tm.PosterProvider
	}
	byNum := map[int]int{}
	for i, e := range al.Episodes {
		byNum[e.Episode] = i
	}
	for _, te := range tm.Episodes {
		i, ok := byNum[te.Episode]
		if !ok {
			al.Episodes = append(al.Episodes, te)
			continue
		}
		e := &al.Episodes[i]
		if e.Title == "" {
			e.Title = te.Title
		}
		if e.Overview == "" {
			e.Overview = te.Overview
		}
		if e.AirDate == "" {
			e.AirDate = te.AirDate
		}
		if e.StillURL == "" {
			e.StillURL = te.StillURL
		}
		if e.RuntimeMin == 0 {
			e.RuntimeMin = te.RuntimeMin
		}
		if e.Rating == 0 {
			e.Rating = te.Rating
		}
		if len(e.Credits) == 0 {
			e.Credits = te.Credits
		}
	}
	return al
}
