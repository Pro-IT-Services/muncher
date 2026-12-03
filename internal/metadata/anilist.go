package metadata

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// AniList looks anime up on anilist.co. Its GraphQL API needs no key but
// allows only 30 to 90 requests a minute, so every request waits its turn
// (shared by the whole process) and answers are cached for a week.
// MUNCHER_ANILIST_URL points it at a stand-in.
//
// AniList keeps each season of a series as its own entry, linked by
// "sequel" relations; a show's seasons follow that chain.
type AniList struct {
	base  string
	http  *http.Client
	cache db.Cache
	gap   time.Duration // between requests; none for a local stand-in
}

// ProviderAniList is the id key AniList matches are stored under.
const ProviderAniList = domain.ProviderAniList

var (
	alMu   sync.Mutex
	alNext time.Time
)

const (
	alGap = 2100 * time.Millisecond // under 30 a minute, AniList's lowest limit
	alTTL = 7 * 24 * time.Hour
)

// errAniListBusy means AniList asked to slow down for longer than is worth
// waiting; the refresh is retried later.
var errAniListBusy = errors.New("anilist: rate limited, try again later")

// NewAniList returns a client; cache may be nil.
func NewAniList(cache db.Cache) *AniList {
	a := &AniList{base: "https://graphql.anilist.co", http: &http.Client{Timeout: 20 * time.Second}, cache: cache, gap: alGap}
	if v := os.Getenv("MUNCHER_ANILIST_URL"); v != "" {
		a.base = strings.TrimSuffix(v, "/")
		if u, err := url.Parse(v); err == nil && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost") {
			a.gap = 0
		}
	}
	return a
}

// AniListHosts are the hosts AniList images are downloaded from.
func AniListHosts() []string {
	hosts := []string{"s4.anilist.co"}
	if v := os.Getenv("MUNCHER_ANILIST_URL"); v != "" {
		if u, err := url.Parse(v); err == nil && u.Host != "" {
			hosts = append(hosts, u.Host)
		}
	}
	return hosts
}

func alWait(ctx context.Context, gap time.Duration) error {
	if gap <= 0 {
		return nil
	}
	alMu.Lock()
	now := time.Now()
	at := alNext
	if at.Before(now) {
		at = now
	}
	alNext = at.Add(gap)
	alMu.Unlock()
	return sleepCtx(ctx, time.Until(at))
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// query runs one GraphQL query; out receives the "data" object. A missing
// entry is errNotFound.
func (a *AniList) query(ctx context.Context, q string, vars map[string]any, out any) error {
	body, err := json.Marshal(map[string]any{"query": q, "variables": vars})
	if err != nil {
		return err
	}
	sum := sha256.Sum256(body)
	cacheKey := "anilist:" + hex.EncodeToString(sum[:])
	if a.cache != nil && !isFresh(ctx) {
		if b, ok, err := a.cache.Get(ctx, cacheKey); err == nil && ok {
			if len(b) == 0 {
				return errNotFound
			}
			return json.Unmarshal(b, out)
		}
	}
	for attempt := 0; ; attempt++ {
		if err := alWait(ctx, a.gap); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.base, strings.NewReader(string(body)))
		if err != nil {
			return errors.New("anilist: bad request")
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", userAgent())
		resp, err := a.http.Do(req)
		if err != nil {
			return fmt.Errorf("anilist: %w", err)
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusOK:
		case http.StatusNotFound:
			if a.cache != nil {
				_ = a.cache.Put(ctx, cacheKey, []byte{}, alTTL)
			}
			return errNotFound
		case http.StatusTooManyRequests:
			wait, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
			if wait <= 0 {
				wait = 60
			}
			if attempt >= 2 || wait > 65 {
				return errAniListBusy
			}
			if err := sleepCtx(ctx, time.Duration(wait)*time.Second); err != nil {
				return err
			}
			continue
		default:
			return fmt.Errorf("anilist: HTTP %d", resp.StatusCode)
		}
		var env struct {
			Data   json.RawMessage `json:"data"`
			Errors []struct {
				Message string `json:"message"`
				Status  int    `json:"status"`
			} `json:"errors"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			return fmt.Errorf("anilist: %w", err)
		}
		if len(env.Errors) > 0 {
			if env.Errors[0].Status == http.StatusNotFound {
				return errNotFound
			}
			return fmt.Errorf("anilist: %s", env.Errors[0].Message)
		}
		if a.cache != nil {
			_ = a.cache.Put(ctx, cacheKey, env.Data, alTTL)
		}
		return json.Unmarshal(env.Data, out)
	}
}

// ── answers ──────────────────────────────────────────────────────────────

type alDate struct {
	Year  *int `json:"year"`
	Month *int `json:"month"`
	Day   *int `json:"day"`
}

func (d alDate) year() int {
	if d.Year == nil {
		return 0
	}
	return *d.Year
}

// String is the date as YYYY-MM-DD, or "" when the day is not known.
func (d alDate) String() string {
	if d.Year == nil || d.Month == nil || d.Day == nil {
		return ""
	}
	return fmt.Sprintf("%04d-%02d-%02d", *d.Year, *d.Month, *d.Day)
}

type alTitle struct {
	Romaji  string `json:"romaji"`
	English string `json:"english"`
	Native  string `json:"native"`
}

type alPerson struct {
	ID   int `json:"id"`
	Name struct {
		Full string `json:"full"`
	} `json:"name"`
	Image struct {
		Large string `json:"large"`
	} `json:"image"`
}

type alRelated struct {
	ID        int     `json:"id"`
	Type      string  `json:"type"`
	Format    string  `json:"format"`
	Episodes  *int    `json:"episodes"`
	StartDate alDate  `json:"startDate"`
	Title     alTitle `json:"title"`
}

type alMedia struct {
	ID              int      `json:"id"`
	IDMal           *int     `json:"idMal"`
	Format          string   `json:"format"`
	Status          string   `json:"status"`
	Episodes        *int     `json:"episodes"`
	Duration        *int     `json:"duration"`
	IsAdult         bool     `json:"isAdult"`
	AverageScore    *int     `json:"averageScore"`
	Popularity      int      `json:"popularity"`
	CountryOfOrigin string   `json:"countryOfOrigin"`
	Title           alTitle  `json:"title"`
	Synonyms        []string `json:"synonyms"`
	Description     string   `json:"description"`
	StartDate       alDate   `json:"startDate"`
	Genres          []string `json:"genres"`
	CoverImage      struct {
		ExtraLarge string `json:"extraLarge"`
		Large      string `json:"large"`
	} `json:"coverImage"`
	BannerImage string `json:"bannerImage"`
	Studios     struct {
		Nodes []struct {
			Name              string `json:"name"`
			IsAnimationStudio bool   `json:"isAnimationStudio"`
		} `json:"nodes"`
	} `json:"studios"`
	Relations struct {
		Edges []struct {
			RelationType string    `json:"relationType"`
			Node         alRelated `json:"node"`
		} `json:"edges"`
	} `json:"relations"`
	Staff struct {
		Edges []struct {
			Role string   `json:"role"`
			Node alPerson `json:"node"`
		} `json:"edges"`
	} `json:"staff"`
	Characters struct {
		Edges []struct {
			Role string `json:"role"`
			Node struct {
				Name struct {
					Full string `json:"full"`
				} `json:"name"`
			} `json:"node"`
			VoiceActors []alPerson `json:"voiceActors"`
		} `json:"edges"`
	} `json:"characters"`
	StreamingEpisodes []struct {
		Title string `json:"title"`
	} `json:"streamingEpisodes"`
}

const alSearchQuery = `query ($search: String, $formats: [MediaFormat]) {
  Page(perPage: 15) {
    media(search: $search, type: ANIME, format_in: $formats, sort: SEARCH_MATCH) {
      id format popularity synonyms
      title { romaji english native }
      startDate { year month day }
      coverImage { large }
      description(asHtml: false)
    }
  }
}`

const alMediaQuery = `query ($id: Int) {
  Media(id: $id, type: ANIME) {
    id idMal format status episodes duration isAdult averageScore popularity countryOfOrigin synonyms
    title { romaji english native }
    description(asHtml: false)
    startDate { year month day }
    genres
    coverImage { extraLarge large }
    bannerImage
    studios(isMain: true) { nodes { name isAnimationStudio } }
    relations { edges { relationType node { id type format episodes startDate { year month day } title { romaji english native } } } }
    staff(perPage: 12, sort: [RELEVANCE]) { edges { role node { id name { full } image { large } } } }
    characters(perPage: 15, sort: [ROLE, RELEVANCE]) { edges { role node { name { full } } voiceActors(language: JAPANESE) { id name { full } image { large } } } }
    streamingEpisodes { title }
  }
}`

// Formats searched for films and for series.
var (
	alMovieFormats = []string{"MOVIE", "SPECIAL", "OVA", "ONA"}
	alShowFormats  = []string{"TV", "TV_SHORT", "ONA", "OVA"}
)

// Search finds anime by title. Each candidate's Title is whichever of its
// names (English, romaji, other names) is closest to the title searched
// for, so scoring sees the name the files use.
func (a *AniList) Search(ctx context.Context, title string, movie bool) ([]Candidate, error) {
	formats := alShowFormats
	if movie {
		formats = alMovieFormats
	}
	var out struct {
		Page struct {
			Media []alMedia `json:"media"`
		} `json:"Page"`
	}
	if err := a.query(ctx, alSearchQuery, map[string]any{"search": title, "formats": formats}, &out); err != nil {
		if errors.Is(err, errNotFound) {
			return nil, nil
		}
		return nil, err
	}
	cands := make([]Candidate, 0, len(out.Page.Media))
	for _, m := range out.Page.Media {
		names := append([]string{m.Title.English, m.Title.Romaji}, m.Synonyms...)
		best, bestSim := "", -1.0
		for _, n := range names {
			if n == "" {
				continue
			}
			if s := similarity(title, n); s > bestSim {
				best, bestSim = n, s
			}
		}
		other := m.Title.Romaji
		if other == best {
			other = m.Title.English
		}
		cands = append(cands, Candidate{
			Provider: ProviderAniList, ID: strconv.Itoa(m.ID), Title: best, OriginalTitle: other,
			Year: m.StartDate.year(), Overview: cleanAniListText(m.Description), PosterURL: m.CoverImage.Large,
			Popularity: float64(m.Popularity) / 1000,
		})
	}
	return cands, nil
}

// Find returns the accepted match for a title, if any.
func (a *AniList) Find(ctx context.Context, title string, year int, movie bool) (*Candidate, error) {
	return find(ctx, func(ctx context.Context, t string, _ int) ([]Candidate, error) { return a.Search(ctx, t, movie) }, title, year)
}

// Media returns one entry with its relations, studios, staff and cast.
func (a *AniList) Media(ctx context.Context, id string) (*alMedia, error) {
	n, err := strconv.Atoi(id)
	if err != nil || n <= 0 {
		return nil, errNotFound
	}
	var out struct {
		Media *alMedia `json:"Media"`
	}
	if err := a.query(ctx, alMediaQuery, map[string]any{"id": n}, &out); err != nil {
		return nil, err
	}
	if out.Media == nil {
		return nil, errNotFound
	}
	return out.Media, nil
}

// SequelAny is the entry the "sequel" relation points at, whatever it is (a
// film between two seasons); nil when there is none.
func (m *alMedia) SequelAny() *alRelated {
	for i := range m.Relations.Edges {
		e := &m.Relations.Edges[i]
		if e.RelationType == "SEQUEL" && e.Node.Type == "ANIME" && e.Node.Format != "MUSIC" {
			return &e.Node
		}
	}
	return nil
}

// Sequel is the next season: the entry the "sequel" relation points at,
// preferring another series over a film or special. Nil when there is none.
func (m *alMedia) Sequel() *alRelated {
	var pick *alRelated
	for i := range m.Relations.Edges {
		e := &m.Relations.Edges[i]
		if e.RelationType != "SEQUEL" || e.Node.Type != "ANIME" {
			continue
		}
		switch e.Node.Format {
		case "TV", "TV_SHORT":
			return &e.Node
		case "ONA":
			if pick == nil {
				pick = &e.Node
			}
		}
	}
	return pick
}

// ── turning answers into metadata ────────────────────────────────────────

var (
	alTagRE    = regexp.MustCompile(`<[^>]*>`)
	alSourceRE = regexp.MustCompile(`(?is)\s*[\(\[]\s*(?:source|written by)[^\)\]]*[\)\]]\s*$`)
	alNoteRE   = regexp.MustCompile(`(?is)\n\s*(?:note|notes)\s*:.*$`)
)

// cleanAniListText turns AniList's description (light HTML, a closing
// "(Source: …)") into plain text.
func cleanAniListText(s string) string {
	s = strings.NewReplacer("<br>", "\n", "<br/>", "\n", "<br />", "\n").Replace(s)
	s = html.UnescapeString(alTagRE.ReplaceAllString(s, ""))
	s = alNoteRE.ReplaceAllString(s, "")
	s = alSourceRE.ReplaceAllString(strings.TrimSpace(s), "")
	return strings.TrimSpace(regexp.MustCompile(`\n{3,}`).ReplaceAllString(s, "\n\n"))
}

// AnimeTitles says which name an anime library shows: "english" (the
// default; romaji when there is no English name) or "romaji".
type AnimeTitles string

const (
	AnimeTitlesEnglish AnimeTitles = "english"
	AnimeTitlesRomaji  AnimeTitles = "romaji"
)

func (m *alMedia) title(pref AnimeTitles) string {
	if pref == AnimeTitlesRomaji || m.Title.English == "" {
		if m.Title.Romaji != "" {
			return m.Title.Romaji
		}
	}
	if m.Title.English != "" {
		return m.Title.English
	}
	return m.Title.Native
}

var alStatus = map[string]string{
	"FINISHED": "Ended", "RELEASING": "Returning Series", "HIATUS": "Returning Series",
	"NOT_YET_RELEASED": "In Production", "CANCELLED": "Canceled",
}

var alLanguage = map[string]string{"JP": "ja", "CN": "zh", "KR": "ko", "TW": "zh"}

// ItemMeta turns an entry into metadata for a movie or show.
func (m *alMedia) ItemMeta(pref AnimeTitles) *ItemMeta {
	out := &ItemMeta{
		IDs:              map[string]string{ProviderAniList: strconv.Itoa(m.ID)},
		Title:            m.title(pref),
		OriginalTitle:    m.Title.Native,
		Overview:         cleanAniListText(m.Description),
		ReleaseDate:      m.StartDate.String(),
		Year:             m.StartDate.year(),
		Genres:           m.Genres,
		OriginalLanguage: alLanguage[m.CountryOfOrigin],
		Status:           alStatus[m.Status],
	}
	if m.IDMal != nil && *m.IDMal > 0 {
		out.IDs["mal"] = strconv.Itoa(*m.IDMal)
	}
	if m.Duration != nil {
		out.RuntimeMin = *m.Duration
	}
	if m.AverageScore != nil && *m.AverageScore > 0 {
		out.Rating = float64(*m.AverageScore) / 10
	}
	if m.IsAdult {
		out.ContentRating = "R18+"
	}
	for _, s := range m.Studios.Nodes {
		if s.IsAnimationStudio && s.Name != "" {
			out.Studios = append(out.Studios, s.Name)
		}
	}
	if len(out.Studios) == 0 {
		for _, s := range m.Studios.Nodes {
			out.Studios = append(out.Studios, s.Name)
		}
	}
	// Crew first by importance, then the Japanese voice cast, main roles first.
	for _, e := range m.Staff.Edges {
		if role := alStaffRole(e.Role); role != "" {
			out.Credits = append(out.Credits, PersonCredit{Name: e.Node.Name.Full, Role: role, ProfileURL: e.Node.Image.Large,
				ImageProvider: ProviderAniList})
		}
	}
	order := 0
	for _, e := range m.Characters.Edges {
		for _, va := range e.VoiceActors {
			out.Credits = append(out.Credits, PersonCredit{Name: va.Name.Full, Role: "actor", Character: e.Node.Name.Full,
				Order: order, ProfileURL: va.Image.Large, ImageProvider: ProviderAniList})
			order++
			break // the first voice actor of each character
		}
	}
	if u := m.CoverImage.ExtraLarge; u != "" {
		out.Images = append(out.Images, ImageMeta{Kind: "poster", URL: u, Provider: ProviderAniList})
	} else if u := m.CoverImage.Large; u != "" {
		out.Images = append(out.Images, ImageMeta{Kind: "poster", URL: u, Provider: ProviderAniList})
	}
	if m.BannerImage != "" {
		out.Images = append(out.Images, ImageMeta{Kind: "banner", URL: m.BannerImage, Provider: ProviderAniList})
	}
	return out
}

// alStaffRole maps AniList's staff roles onto Muncher's: the series'
// director, the writers of the story, the creator of the original and the
// composer. Episode-level roles are left out.
func alStaffRole(role string) string {
	r := strings.ToLower(role)
	switch {
	case strings.HasPrefix(r, "original creator"), strings.HasPrefix(r, "original story"):
		return "creator"
	case r == "director" || strings.HasPrefix(r, "director ("), strings.HasPrefix(r, "chief director"):
		return "director"
	case strings.HasPrefix(r, "series composition"), strings.HasPrefix(r, "script") && !strings.Contains(r, "ep"):
		return "writer"
	case strings.HasPrefix(r, "music") && !strings.Contains(r, "theme"):
		return "composer"
	}
	return ""
}

var alEpisodeTitleRE = regexp.MustCompile(`(?i)^\s*episode\s+(\d+)\s*[-:–]\s*(.+?)\s*$`)

// SeasonMeta describes the entry as season n: its name, overview, poster,
// and the episode titles AniList knows from streaming sites.
func (m *alMedia) SeasonMeta(n int, pref AnimeTitles) *SeasonMeta {
	sm := &SeasonMeta{Number: n, Name: m.title(pref), Overview: cleanAniListText(m.Description),
		AirDate: m.StartDate.String(), PosterURL: m.CoverImage.ExtraLarge, PosterProvider: ProviderAniList}
	if m.Episodes != nil {
		sm.EpisodeCount = *m.Episodes
	}
	seen := map[int]bool{}
	for _, se := range m.StreamingEpisodes {
		p := alEpisodeTitleRE.FindStringSubmatch(se.Title)
		if p == nil {
			continue
		}
		ep, _ := strconv.Atoi(p[1])
		if ep <= 0 || seen[ep] {
			continue
		}
		seen[ep] = true
		sm.Episodes = append(sm.Episodes, EpisodeMeta{Season: n, Episode: ep, Title: p[2]})
	}
	return sm
}

// imageProvider is the provider recorded for a person's picture.
func (c PersonCredit) imageProvider() string {
	if c.ImageProvider != "" {
		return c.ImageProvider
	}
	return domain.ProviderTMDb
}
