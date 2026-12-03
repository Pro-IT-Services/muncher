package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/lang"
	"muncher/internal/ratings"
)

// TMDb endpoints. MUNCHER_TMDB_URL and MUNCHER_TMDB_IMAGE_URL point them at
// a stand-in server for development and tests.
const (
	defaultTMDbURL   = "https://api.themoviedb.org/3"
	defaultImageBase = "https://image.tmdb.org/t/p"
)

// Image sizes fetched from TMDb (it scales them for us).
const (
	posterSize   = "w780"
	backdropSize = "w1280"
	logoSize     = "w500"
	profileSize  = "w185"
	stillSize    = "w780"
)

// ErrNoTMDbKey means no API key is configured.
var ErrNoTMDbKey = errors.New("no TMDb API key configured")

// ErrTMDbAuth means TMDb rejected the key.
var ErrTMDbAuth = errors.New("TMDb rejected the API key")

// TMDb is a client for The Movie Database API.
type TMDb struct {
	key       string
	language  string // en-US
	country   string // US
	base      string
	imageBase string
	http      *http.Client

	cache db.Cache // optional

	mu      sync.Mutex
	tokens  float64
	last    time.Time
	perSec  float64
	burst   float64
	retries int
}

// NewTMDb returns a client. key is a v3 API key or a v4 read access token.
func NewTMDb(key, language, country string) *TMDb {
	base, img := defaultTMDbURL, defaultImageBase
	if v := os.Getenv("MUNCHER_TMDB_URL"); v != "" {
		base = strings.TrimSuffix(v, "/")
	}
	if v := os.Getenv("MUNCHER_TMDB_IMAGE_URL"); v != "" {
		img = strings.TrimSuffix(v, "/")
	}
	return &TMDb{
		key: key, language: language, country: country, base: base, imageBase: img,
		http:   &http.Client{Timeout: 20 * time.Second},
		perSec: 20, burst: 20, tokens: 20, retries: 3,
	}
}

// TMDbImage is the address of a TMDb image file (path as TMDb gives it) in a size.
func TMDbImage(size, path string) string { return NewTMDb("", "", "").img(size, path) }

// SetCache makes the client keep answers in c (cache.db).
func (t *TMDb) SetCache(c db.Cache) { t.cache = c }

type freshKey struct{}

// Fresh marks ctx so provider calls made with it skip cached answers (the
// new answers are still stored). Used when an admin asks for a refresh.
func Fresh(ctx context.Context) context.Context { return context.WithValue(ctx, freshKey{}, true) }

func isFresh(ctx context.Context) bool { v, _ := ctx.Value(freshKey{}).(bool); return v }

// tmdbTTL is how long an answer is kept: lists change during the day,
// details rarely, and the key check never.
func tmdbTTL(path string) time.Duration {
	switch {
	case strings.HasPrefix(path, "/configuration"):
		return 0
	case strings.HasPrefix(path, "/search/"):
		return time.Hour
	case strings.HasPrefix(path, "/trending/"), strings.HasPrefix(path, "/discover/"),
		strings.HasSuffix(path, "/popular"), strings.HasSuffix(path, "/upcoming"),
		strings.HasSuffix(path, "/now_playing"), strings.HasSuffix(path, "/on_the_air"), strings.HasSuffix(path, "/top_rated"):
		return 3 * time.Hour
	case strings.HasPrefix(path, "/find/"), strings.HasPrefix(path, "/genre/"):
		return 7 * 24 * time.Hour
	}
	return 24 * time.Hour
}

// ImageOrigin is the scheme and host of the provider's image server, for the
// web interface's content security policy (match candidates show posters
// straight from TMDb).
func ImageOrigin() string {
	u, err := url.Parse(NewTMDb("", "", "").imageBase)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// ImageHost is the host images are downloaded from (for the download allow-list).
func (t *TMDb) ImageHost() string {
	u, err := url.Parse(t.imageBase)
	if err != nil {
		return ""
	}
	return u.Host
}

// wait applies a token-bucket rate limit (TMDb allows roughly 40 requests/s).
func (t *TMDb) wait(ctx context.Context) error {
	for {
		t.mu.Lock()
		now := time.Now()
		if !t.last.IsZero() {
			t.tokens = min(t.burst, t.tokens+now.Sub(t.last).Seconds()*t.perSec)
		}
		t.last = now
		if t.tokens >= 1 {
			t.tokens--
			t.mu.Unlock()
			return nil
		}
		need := time.Duration((1 - t.tokens) / t.perSec * float64(time.Second))
		t.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(need):
		}
	}
}

// get fetches path with query into dst, retrying on 429 and 5xx.
func (t *TMDb) get(ctx context.Context, path string, q url.Values, dst any) error {
	if t.key == "" {
		return ErrNoTMDbKey
	}
	if q == nil {
		q = url.Values{}
	}
	// The key is not part of the cache key: answers do not depend on it.
	cacheKey, ttl := "tmdb:"+path+"?"+q.Encode(), tmdbTTL(path)
	if t.cache != nil && ttl > 0 && !isFresh(ctx) {
		if b, ok, err := t.cache.Get(ctx, cacheKey); err == nil && ok && json.Unmarshal(b, dst) == nil {
			return nil
		}
	}
	bearer := strings.HasPrefix(t.key, "eyJ") // v4 read access tokens are JWTs
	if !bearer {
		q.Set("api_key", t.key)
	}
	u := t.base + path + "?" + q.Encode()
	var lastErr error
	for attempt := 0; attempt <= t.retries; attempt++ {
		if err := t.wait(ctx); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return withoutURL(path, err)
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "Muncher media server")
		if bearer {
			req.Header.Set("Authorization", "Bearer "+t.key)
		}
		resp, err := t.http.Do(req)
		if err != nil {
			lastErr = withoutURL(path, err)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			sleep(ctx, backoff(attempt))
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusOK:
			if err := json.Unmarshal(body, dst); err != nil {
				return fmt.Errorf("tmdb %s: %w", path, err)
			}
			if t.cache != nil && ttl > 0 {
				_ = t.cache.Put(ctx, cacheKey, body, ttl) // a cache that fails is only slower
			}
			return nil
		case resp.StatusCode == http.StatusUnauthorized:
			return ErrTMDbAuth
		case resp.StatusCode == http.StatusNotFound:
			return fmt.Errorf("tmdb %s: %w", path, errNotFound)
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
			lastErr = fmt.Errorf("tmdb %s: HTTP %d", path, resp.StatusCode)
			wait := backoff(attempt)
			if ra, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && ra > 0 && ra < 60 {
				wait = time.Duration(ra) * time.Second
			}
			sleep(ctx, wait)
		default:
			return fmt.Errorf("tmdb %s: HTTP %d", path, resp.StatusCode)
		}
	}
	return lastErr
}

var errNotFound = errors.New("not found")

// withoutURL drops the request URL from a transport error. A v3 API key is
// part of that URL, and these errors end up in logs and in job records that
// admins can see.
func withoutURL(path string, err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	if err == nil {
		err = errors.New("request failed")
	}
	return fmt.Errorf("tmdb %s: %w", path, err)
}

func backoff(attempt int) time.Duration { return time.Duration(250*(1<<attempt)) * time.Millisecond }

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func (t *TMDb) img(size, path string) string {
	if path == "" {
		return ""
	}
	return t.imageBase + "/" + size + path
}

// Check verifies the key works.
func (t *TMDb) Check(ctx context.Context) error {
	var out struct {
		Images struct {
			BaseURL string `json:"secure_base_url"`
		} `json:"images"`
	}
	return t.get(ctx, "/configuration", nil, &out)
}

func yearOf(date string) int {
	if len(date) >= 4 {
		y, _ := strconv.Atoi(date[:4])
		return y
	}
	return 0
}

// ── search ───────────────────────────────────────────────────────────────

type tmdbSearchResult struct {
	ID            int      `json:"id"`
	Title         string   `json:"title"`
	Name          string   `json:"name"`
	OriginalTitle string   `json:"original_title"`
	OriginalName  string   `json:"original_name"`
	ReleaseDate   string   `json:"release_date"`
	FirstAirDate  string   `json:"first_air_date"`
	Overview      string   `json:"overview"`
	PosterPath    string   `json:"poster_path"`
	Popularity    float64  `json:"popularity"`
	OriginCountry []string `json:"origin_country"`
}

func (t *TMDb) candidate(r tmdbSearchResult) Candidate {
	c := Candidate{
		Provider: "tmdb", ID: strconv.Itoa(r.ID), Title: r.Title, OriginalTitle: r.OriginalTitle,
		Year: yearOf(r.ReleaseDate), Overview: r.Overview, PosterURL: t.img("w342", r.PosterPath), Popularity: r.Popularity,
		Countries: r.OriginCountry,
	}
	if c.Title == "" {
		c.Title, c.OriginalTitle, c.Year = r.Name, r.OriginalName, yearOf(r.FirstAirDate)
	}
	return c
}

// SearchMovies searches movies by title, optionally narrowed by year.
func (t *TMDb) SearchMovies(ctx context.Context, title string, year int) ([]Candidate, error) {
	q := url.Values{"query": {title}, "language": {t.language}, "include_adult": {"false"}}
	if year > 0 {
		q.Set("year", strconv.Itoa(year))
	}
	return t.search(ctx, "/search/movie", q)
}

// SearchShows searches TV shows by title, optionally narrowed by first-air year.
func (t *TMDb) SearchShows(ctx context.Context, title string, year int) ([]Candidate, error) {
	q := url.Values{"query": {title}, "language": {t.language}, "include_adult": {"false"}}
	if year > 0 {
		q.Set("first_air_date_year", strconv.Itoa(year))
	}
	return t.search(ctx, "/search/tv", q)
}

func (t *TMDb) search(ctx context.Context, path string, q url.Values) ([]Candidate, error) {
	var out struct {
		Results []tmdbSearchResult `json:"results"`
	}
	if err := t.get(ctx, path, q, &out); err != nil {
		return nil, err
	}
	cs := make([]Candidate, 0, len(out.Results))
	for _, r := range out.Results {
		cs = append(cs, t.candidate(r))
	}
	return cs, nil
}

// FindByIMDb resolves an IMDb id to a TMDb id ("movie" or "tv").
func (t *TMDb) FindByIMDb(ctx context.Context, imdbID, kind string) (string, error) {
	var out struct {
		Movies []tmdbSearchResult `json:"movie_results"`
		TV     []tmdbSearchResult `json:"tv_results"`
	}
	if err := t.get(ctx, "/find/"+url.PathEscape(imdbID), url.Values{"external_source": {"imdb_id"}}, &out); err != nil {
		return "", err
	}
	list := out.Movies
	if kind == "tv" {
		list = out.TV
	}
	if len(list) == 0 {
		return "", errNotFound
	}
	return strconv.Itoa(list[0].ID), nil
}

// ── details ──────────────────────────────────────────────────────────────

type tmdbNamed struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	ISO31661    string `json:"iso_3166_1"`
	ProfilePath string `json:"profile_path"`
}

type tmdbPerson struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Character   string `json:"character"`
	Order       int    `json:"order"`
	Job         string `json:"job"`
	Department  string `json:"department"`
	ProfilePath string `json:"profile_path"`
}

type tmdbCredits struct {
	Cast []tmdbPerson `json:"cast"`
	Crew []tmdbPerson `json:"crew"`
}

type tmdbImage struct {
	FilePath string  `json:"file_path"`
	Language *string `json:"iso_639_1"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	Votes    float64 `json:"vote_average"`
}

type tmdbImages struct {
	Posters   []tmdbImage `json:"posters"`
	Backdrops []tmdbImage `json:"backdrops"`
	Logos     []tmdbImage `json:"logos"`
}

type tmdbMovie struct {
	ID               int         `json:"id"`
	IMDbID           string      `json:"imdb_id"`
	Title            string      `json:"title"`
	OriginalTitle    string      `json:"original_title"`
	Overview         string      `json:"overview"`
	Tagline          string      `json:"tagline"`
	ReleaseDate      string      `json:"release_date"`
	Runtime          int         `json:"runtime"`
	Genres           []tmdbNamed `json:"genres"`
	Companies        []tmdbNamed `json:"production_companies"`
	Countries        []tmdbNamed `json:"production_countries"`
	VoteAverage      float64     `json:"vote_average"`
	OriginalLanguage string      `json:"original_language"`
	Status           string      `json:"status"`
	PosterPath       string      `json:"poster_path"`
	BackdropPath     string      `json:"backdrop_path"`
	Collection       *struct {
		ID           int    `json:"id"`
		Name         string `json:"name"`
		PosterPath   string `json:"poster_path"`
		BackdropPath string `json:"backdrop_path"`
	} `json:"belongs_to_collection"`
	Credits      tmdbCredits `json:"credits"`
	ReleaseDates struct {
		Results []struct {
			ISO31661 string `json:"iso_3166_1"`
			Dates    []struct {
				Certification string `json:"certification"`
				Type          int    `json:"type"`
			} `json:"release_dates"`
		} `json:"results"`
	} `json:"release_dates"`
	Images       tmdbImages       `json:"images"`
	Translations tmdbTranslations `json:"translations"`
}

func names(ns []tmdbNamed) []string {
	out := make([]string, 0, len(ns))
	for _, n := range ns {
		if n.Name != "" {
			out = append(out, n.Name)
		}
	}
	return out
}

func (t *TMDb) imageLanguages() string {
	l, _, _ := strings.Cut(t.language, "-")
	if l == "en" {
		return "en,null"
	}
	return l + ",en,null"
}

func (t *TMDb) credits(c tmdbCredits, maxCast int) []PersonCredit {
	var out []PersonCredit
	for i, p := range c.Cast {
		if i >= maxCast {
			break
		}
		out = append(out, PersonCredit{TmdbID: strconv.Itoa(p.ID), Name: p.Name, Role: "actor", Character: p.Character,
			Order: p.Order, ProfileURL: t.img(profileSize, p.ProfilePath)})
	}
	seen := map[string]bool{}
	for _, p := range c.Crew {
		role := ""
		switch {
		case p.Job == "Director":
			role = "director"
		case p.Department == "Writing" && (p.Job == "Screenplay" || p.Job == "Writer" || p.Job == "Story" || p.Job == "Novel" || p.Job == "Teleplay"):
			role = "writer"
		case p.Job == "Producer":
			role = "producer"
		case p.Job == "Original Music Composer" || p.Job == "Music":
			role = "composer"
		default:
			continue
		}
		key := strconv.Itoa(p.ID) + role
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, PersonCredit{TmdbID: strconv.Itoa(p.ID), Name: p.Name, Role: role,
			Order: len(out), ProfileURL: t.img(profileSize, p.ProfilePath)})
	}
	return out
}

func (t *TMDb) images(im tmdbImages) []ImageMeta {
	var out []ImageMeta
	add := func(kind, size string, list []tmdbImage, max int) {
		sorted := append([]tmdbImage(nil), list...)
		sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Votes > sorted[j].Votes })
		for i, m := range sorted {
			if i >= max {
				break
			}
			lang := ""
			if m.Language != nil {
				lang = *m.Language
			}
			out = append(out, ImageMeta{Kind: kind, URL: t.img(size, m.FilePath), Language: lang, Width: m.Width, Height: m.Height, Votes: m.Votes})
		}
	}
	add("poster", posterSize, im.Posters, 12)
	add("backdrop", backdropSize, im.Backdrops, 12)
	add("logo", logoSize, im.Logos, 6)
	return out
}

// Movie fetches a movie's full details.
func (t *TMDb) Movie(ctx context.Context, id string) (*ItemMeta, error) {
	var m tmdbMovie
	q := url.Values{
		"language":               {t.language},
		"append_to_response":     {"credits,release_dates,images,translations"},
		"include_image_language": {t.imageLanguages()},
	}
	if err := t.get(ctx, "/movie/"+url.PathEscape(id), q, &m); err != nil {
		return nil, err
	}
	// Untranslated overviews come back empty: fall back to English.
	if m.Overview == "" && !strings.HasPrefix(t.language, "en") {
		var en tmdbMovie
		if err := t.get(ctx, "/movie/"+url.PathEscape(id), url.Values{"language": {"en-US"}}, &en); err == nil {
			m.Overview = en.Overview
			if m.Tagline == "" {
				m.Tagline = en.Tagline
			}
		}
	}
	out := &ItemMeta{
		IDs:   map[string]string{"tmdb": strconv.Itoa(m.ID), "imdb": m.IMDbID},
		Title: m.Title, OriginalTitle: m.OriginalTitle, Overview: m.Overview, Tagline: m.Tagline,
		ReleaseDate: m.ReleaseDate, Year: yearOf(m.ReleaseDate), RuntimeMin: m.Runtime, Genres: names(m.Genres),
		Studios: names(m.Companies), Rating: m.VoteAverage, OriginalLanguage: m.OriginalLanguage, Status: m.Status,
		Credits: t.credits(m.Credits, 20), Images: t.images(m.Images),
	}
	for _, c := range m.Countries {
		out.Countries = append(out.Countries, c.Name)
	}
	if len(out.Countries) > 3 {
		out.Countries = out.Countries[:3]
	}
	if len(out.Studios) > 3 {
		out.Studios = out.Studios[:3]
	}
	out.ContentRating = t.movieCertification(m)
	out.Translations = m.Translations.byLanguage()
	if m.Collection != nil {
		out.Collection = &CollectionMeta{TmdbID: strconv.Itoa(m.Collection.ID), Name: m.Collection.Name,
			PosterURL: t.img(posterSize, m.Collection.PosterPath), BackdropURL: t.img(backdropSize, m.Collection.BackdropPath)}
	}
	ensureMainImages(out, t.img(posterSize, m.PosterPath), t.img(backdropSize, m.BackdropPath))
	return out, nil
}

// ensureMainImages adds the primary poster and backdrop when the images
// list (filtered by language) lacks them.
func ensureMainImages(m *ItemMeta, poster, backdrop string) {
	has := map[string]bool{}
	for _, im := range m.Images {
		has[im.URL] = true
	}
	if poster != "" && !has[poster] {
		m.Images = append([]ImageMeta{{Kind: "poster", URL: poster, Votes: 100}}, m.Images...)
	}
	if backdrop != "" && !has[backdrop] {
		m.Images = append(m.Images, ImageMeta{Kind: "backdrop", URL: backdrop, Votes: 100})
	}
}

func (t *TMDb) movieCertification(m tmdbMovie) string {
	pick := func(country string) string {
		for _, r := range m.ReleaseDates.Results {
			if r.ISO31661 != country {
				continue
			}
			for _, d := range r.Dates {
				if d.Certification != "" && (d.Type == 3 || d.Type == 2 || d.Type == 4) {
					return d.Certification
				}
			}
			for _, d := range r.Dates {
				if d.Certification != "" {
					return d.Certification
				}
			}
		}
		return ""
	}
	if c := pick(t.country); c != "" {
		return withCountry(t.country, c)
	}
	return withCountry("US", pick("US"))
}

// withCountry keeps the issuing country with a label whose meaning depends
// on it ("C" is for children in Canada, adults only in Mexico).
func withCountry(country, label string) string {
	if label != "" && country != "" && ratings.Ambiguous(label) {
		return strings.ToUpper(country) + ":" + label
	}
	return label
}

type tmdbShow struct {
	ID               int         `json:"id"`
	Name             string      `json:"name"`
	OriginalName     string      `json:"original_name"`
	Overview         string      `json:"overview"`
	Tagline          string      `json:"tagline"`
	FirstAirDate     string      `json:"first_air_date"`
	EpisodeRunTime   []int       `json:"episode_run_time"`
	Genres           []tmdbNamed `json:"genres"`
	Networks         []tmdbNamed `json:"networks"`
	OriginCountry    []string    `json:"origin_country"`
	VoteAverage      float64     `json:"vote_average"`
	OriginalLanguage string      `json:"original_language"`
	Status           string      `json:"status"`
	PosterPath       string      `json:"poster_path"`
	BackdropPath     string      `json:"backdrop_path"`
	CreatedBy        []tmdbNamed `json:"created_by"`
	Seasons          []struct {
		Number       int    `json:"season_number"`
		Name         string `json:"name"`
		Overview     string `json:"overview"`
		AirDate      string `json:"air_date"`
		PosterPath   string `json:"poster_path"`
		EpisodeCount int    `json:"episode_count"`
	} `json:"seasons"`
	Credits        tmdbCredits `json:"credits"`
	ContentRatings struct {
		Results []struct {
			ISO31661 string `json:"iso_3166_1"`
			Rating   string `json:"rating"`
		} `json:"results"`
	} `json:"content_ratings"`
	ExternalIDs struct {
		IMDbID string `json:"imdb_id"`
		TVDBID int    `json:"tvdb_id"`
	} `json:"external_ids"`
	Images       tmdbImages       `json:"images"`
	Translations tmdbTranslations `json:"translations"`
}

// Show fetches a TV show's details and its season list (without episodes).
func (t *TMDb) Show(ctx context.Context, id string) (*ItemMeta, error) {
	var s tmdbShow
	q := url.Values{
		"language":               {t.language},
		"append_to_response":     {"credits,content_ratings,external_ids,images,translations"},
		"include_image_language": {t.imageLanguages()},
	}
	if err := t.get(ctx, "/tv/"+url.PathEscape(id), q, &s); err != nil {
		return nil, err
	}
	if s.Overview == "" && !strings.HasPrefix(t.language, "en") {
		var en tmdbShow
		if err := t.get(ctx, "/tv/"+url.PathEscape(id), url.Values{"language": {"en-US"}}, &en); err == nil {
			s.Overview = en.Overview
		}
	}
	out := &ItemMeta{
		IDs:   map[string]string{"tmdb": strconv.Itoa(s.ID), "imdb": s.ExternalIDs.IMDbID},
		Title: s.Name, OriginalTitle: s.OriginalName, Overview: s.Overview, Tagline: s.Tagline,
		ReleaseDate: s.FirstAirDate, Year: yearOf(s.FirstAirDate), Genres: names(s.Genres), Studios: names(s.Networks),
		Countries: s.OriginCountry, Rating: s.VoteAverage, OriginalLanguage: s.OriginalLanguage, Status: s.Status,
		Images: t.images(s.Images),
	}
	if s.ExternalIDs.TVDBID > 0 {
		out.IDs["tvdb"] = strconv.Itoa(s.ExternalIDs.TVDBID)
	}
	if len(s.EpisodeRunTime) > 0 {
		out.RuntimeMin = s.EpisodeRunTime[0]
	}
	for _, c := range s.CreatedBy {
		out.Credits = append(out.Credits, PersonCredit{TmdbID: strconv.Itoa(c.ID), Name: c.Name, Role: "creator",
			Order: len(out.Credits), ProfileURL: t.img(profileSize, c.ProfilePath)})
	}
	for _, c := range t.credits(s.Credits, 20) {
		if c.Role == "actor" {
			out.Credits = append(out.Credits, c)
		}
	}
	for _, r := range s.ContentRatings.Results {
		if r.ISO31661 == t.country {
			out.ContentRating = withCountry(r.ISO31661, r.Rating)
		}
	}
	if out.ContentRating == "" {
		for _, r := range s.ContentRatings.Results {
			if r.ISO31661 == "US" {
				out.ContentRating = withCountry("US", r.Rating)
			}
		}
	}
	for _, se := range s.Seasons {
		out.Seasons = append(out.Seasons, SeasonMeta{Number: se.Number, Name: se.Name, Overview: se.Overview,
			AirDate: se.AirDate, PosterURL: t.img(posterSize, se.PosterPath), EpisodeCount: se.EpisodeCount})
	}
	out.Translations = s.Translations.byLanguage()
	ensureMainImages(out, t.img(posterSize, s.PosterPath), t.img(backdropSize, s.BackdropPath))
	return out, nil
}

// tmdbTranslations are TMDb's translations of a movie or show.
type tmdbTranslations struct {
	Translations []struct {
		Region string `json:"iso_3166_1"`
		Lang   string `json:"iso_639_1"`
		Data   struct {
			Title    string `json:"title"`
			Name     string `json:"name"`
			Overview string `json:"overview"`
			Tagline  string `json:"tagline"`
		} `json:"data"`
	} `json:"translations"`
}

// byLanguage picks one translation per supported language: the language's
// main region first ("pt" from Brazil), the other regions filling gaps.
func (tr tmdbTranslations) byLanguage() map[string]domain.Translation {
	out := map[string]domain.Translation{}
	for _, l := range lang.Supported {
		var t domain.Translation
		for pass := 0; pass < 2; pass++ {
			for _, x := range tr.Translations {
				if x.Lang != l.Code || (pass == 0) != (x.Region == l.Region) {
					continue
				}
				title := x.Data.Title
				if title == "" {
					title = x.Data.Name
				}
				if t.Title == "" {
					t.Title = strings.TrimSpace(title)
				}
				if t.Overview == "" {
					t.Overview = strings.TrimSpace(x.Data.Overview)
				}
				if t.Tagline == "" {
					t.Tagline = strings.TrimSpace(x.Data.Tagline)
				}
			}
		}
		if t.Title != "" || t.Overview != "" || t.Tagline != "" {
			t.Language = l.Code
			out[l.Code] = t
		}
	}
	return out
}

// Season fetches one season with its episodes, in the client's language.
func (t *TMDb) Season(ctx context.Context, showID string, number int) (*SeasonMeta, error) {
	return t.season(ctx, showID, number, t.language)
}

// SeasonIn fetches a season's names and descriptions in another language
// (a two-letter code). Generic names ("Episode 5") come back empty, so that
// the viewer's fallback language can fill them.
func (t *TMDb) SeasonIn(ctx context.Context, showID string, number int, code string) (*SeasonMeta, error) {
	sm, err := t.season(ctx, showID, number, lang.TMDb(code))
	if err != nil || sm == nil {
		return sm, err
	}
	if genericName(sm.Name, number) {
		sm.Name = ""
	}
	for i := range sm.Episodes {
		if genericName(sm.Episodes[i].Title, sm.Episodes[i].Episode) {
			sm.Episodes[i].Title = ""
		}
	}
	return sm, nil
}

// genericName reports whether a name only numbers its season or episode
// ("Episode 5", "Epizóda 5", "Season 2", "第5話"), as TMDb fills in untranslated names.
func genericName(name string, n int) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return true
	}
	num := strconv.Itoa(n)
	return strings.Contains(name, num) && len([]rune(name)) <= 16 && len(strings.Fields(name)) <= 2
}

func (t *TMDb) season(ctx context.Context, showID string, number int, language string) (*SeasonMeta, error) {
	var s struct {
		Number     int    `json:"season_number"`
		Name       string `json:"name"`
		Overview   string `json:"overview"`
		AirDate    string `json:"air_date"`
		PosterPath string `json:"poster_path"`
		Episodes   []struct {
			Season      int          `json:"season_number"`
			Episode     int          `json:"episode_number"`
			Name        string       `json:"name"`
			Overview    string       `json:"overview"`
			AirDate     string       `json:"air_date"`
			Runtime     int          `json:"runtime"`
			VoteAverage float64      `json:"vote_average"`
			StillPath   string       `json:"still_path"`
			Crew        []tmdbPerson `json:"crew"`
			GuestStars  []tmdbPerson `json:"guest_stars"`
		} `json:"episodes"`
	}
	path := "/tv/" + url.PathEscape(showID) + "/season/" + strconv.Itoa(number)
	if err := t.get(ctx, path, url.Values{"language": {language}}, &s); err != nil {
		return nil, err
	}
	out := &SeasonMeta{Number: s.Number, Name: s.Name, Overview: s.Overview, AirDate: s.AirDate,
		PosterURL: t.img(posterSize, s.PosterPath)}
	for _, e := range s.Episodes {
		em := EpisodeMeta{Season: e.Season, Episode: e.Episode, Title: e.Name, Overview: e.Overview, AirDate: e.AirDate,
			RuntimeMin: e.Runtime, Rating: e.VoteAverage, StillURL: t.img(stillSize, e.StillPath)}
		em.Credits = t.credits(tmdbCredits{Crew: e.Crew}, 0)
		for i, g := range e.GuestStars {
			if i >= 10 {
				break
			}
			em.Credits = append(em.Credits, PersonCredit{TmdbID: strconv.Itoa(g.ID), Name: g.Name, Role: "guest",
				Character: g.Character, Order: i, ProfileURL: t.img(profileSize, g.ProfilePath)})
		}
		out.Episodes = append(out.Episodes, em)
	}
	return out, nil
}

// Genres gives TMDb's movie and TV genre names in a language ("sk-SK"), by
// TMDb's genre id (the lists share ids for the genres both have).
func (t *TMDb) Genres(ctx context.Context, language string) (map[int]string, error) {
	out := map[int]string{}
	for _, kind := range []string{"movie", "tv"} {
		var list struct {
			Genres []struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
			} `json:"genres"`
		}
		if err := t.get(ctx, "/genre/"+kind+"/list", url.Values{"language": {language}}, &list); err != nil {
			return nil, err
		}
		for _, g := range list.Genres {
			if g.Name != "" {
				out[g.ID] = g.Name
			}
		}
	}
	return out, nil
}
