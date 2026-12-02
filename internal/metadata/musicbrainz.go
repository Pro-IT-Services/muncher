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
	"strings"
	"sync"
	"time"

	"muncher/internal/buildinfo"
	"muncher/internal/db"
	"muncher/internal/music"
)

// MusicBrainz looks up artists and albums (release groups) on
// musicbrainz.org, and album covers on the Cover Art Archive. It needs no
// key. MusicBrainz allows one request a second per client, so every request
// waits its turn; answers are cached for a month.
// MUNCHER_MUSICBRAINZ_URL and MUNCHER_COVERART_URL point it at stand-ins.
type MusicBrainz struct {
	base     string
	coverArt string
	http     *http.Client
	cache    db.Cache
	gap      time.Duration // between requests; none for a local stand-in
}

// The one-a-second gate is shared by every client in the process.
var (
	mbMu   sync.Mutex
	mbNext time.Time
)

const (
	mbGap = 1100 * time.Millisecond
	mbTTL = 30 * 24 * time.Hour
)

// NewMusicBrainz returns a client; cache may be nil.
func NewMusicBrainz(cache db.Cache) *MusicBrainz {
	m := &MusicBrainz{base: "https://musicbrainz.org/ws/2", coverArt: "https://coverartarchive.org",
		http: &http.Client{Timeout: 20 * time.Second}, cache: cache, gap: mbGap}
	if v := os.Getenv("MUNCHER_MUSICBRAINZ_URL"); v != "" {
		m.base = strings.TrimSuffix(v, "/")
		if u, err := url.Parse(v); err == nil && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost") {
			m.gap = 0
		}
	}
	if v := os.Getenv("MUNCHER_COVERART_URL"); v != "" {
		m.coverArt = strings.TrimSuffix(v, "/")
	}
	return m
}

// CoverArtHosts are the hosts album covers are downloaded from. The Cover
// Art Archive answers with a redirect to the Internet Archive's servers;
// a leading dot allows every subdomain.
func CoverArtHosts() []string {
	hosts := []string{"coverartarchive.org", "archive.org", ".archive.org"}
	if v := os.Getenv("MUNCHER_COVERART_URL"); v != "" {
		if u, err := url.Parse(v); err == nil && u.Host != "" {
			hosts = append(hosts, u.Host)
		}
	}
	return hosts
}

// userAgent names the software only, as MusicBrainz asks clients to.
func userAgent() string {
	return "Muncher/" + buildinfo.Version + " (self-hosted media server)"
}

// mbWait holds the caller until its one-a-second turn.
func mbWait(ctx context.Context, gap time.Duration) error {
	if gap == 0 {
		return nil
	}
	mbMu.Lock()
	now := time.Now()
	at := mbNext
	if at.Before(now) {
		at = now
	}
	mbNext = at.Add(gap)
	mbMu.Unlock()
	if d := time.Until(at); d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	return nil
}

// errMBBusy means MusicBrainz asked to slow down; the refresh is retried later.
var errMBBusy = errors.New("musicbrainz: rate limited, try again later")

func (m *MusicBrainz) get(ctx context.Context, path string, q url.Values) ([]byte, error) {
	q.Set("fmt", "json")
	u := m.base + "/" + path + "?" + q.Encode()
	cacheKey := "musicbrainz:" + path + "?" + q.Encode()
	if m.cache != nil && !isFresh(ctx) {
		if b, ok, err := m.cache.Get(ctx, cacheKey); err == nil && ok {
			return b, nil
		}
	}
	if err := mbWait(ctx, m.gap); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, errors.New("musicbrainz: bad request")
	}
	req.Header.Set("User-Agent", userAgent())
	req.Header.Set("Accept", "application/json")
	resp, err := m.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("musicbrainz: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		if m.cache != nil {
			_ = m.cache.Put(ctx, cacheKey, []byte{}, mbTTL)
		}
		return nil, nil
	case http.StatusServiceUnavailable, http.StatusTooManyRequests:
		return nil, errMBBusy
	default:
		return nil, fmt.Errorf("musicbrainz: HTTP %d", resp.StatusCode)
	}
	if m.cache != nil {
		_ = m.cache.Put(ctx, cacheKey, body, mbTTL)
	}
	return body, nil
}

type mbTag struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type mbArtistCredit struct {
	Name   string `json:"name"`
	Artist struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"artist"`
}

type mbArtist struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	SortName       string  `json:"sort-name"`
	Score          int     `json:"score"`
	Type           string  `json:"type"`
	Country        string  `json:"country"`
	Disambiguation string  `json:"disambiguation"`
	Genres         []mbTag `json:"genres"`
	Tags           []mbTag `json:"tags"`
	LifeSpan       struct {
		Begin string `json:"begin"`
		End   string `json:"end"`
	} `json:"life-span"`
}

type mbReleaseGroup struct {
	ID               string           `json:"id"`
	Title            string           `json:"title"`
	Score            int              `json:"score"`
	PrimaryType      string           `json:"primary-type"`
	FirstReleaseDate string           `json:"first-release-date"`
	Genres           []mbTag          `json:"genres"`
	Tags             []mbTag          `json:"tags"`
	ArtistCredit     []mbArtistCredit `json:"artist-credit"`
}

// MusicArtist is what MusicBrainz says about an artist.
type MusicArtist struct {
	ID       string
	Name     string
	SortName string
	Genres   []string
	Country  string
	Begin    string // YYYY or YYYY-MM-DD
	End      string
	Type     string // Person, Group, Orchestra …
}

// MusicAlbum is what MusicBrainz says about an album (release group).
type MusicAlbum struct {
	GroupID  string
	Title    string
	Date     string // first release: YYYY, YYYY-MM or YYYY-MM-DD
	Type     string // Album, Single, EP …
	Genres   []string
	ArtistID string
}

// topGenres picks up to five genres, most voted first; tags stand in when
// nobody has voted for genres yet.
func topGenres(genres, tags []mbTag) []string {
	list := genres
	if len(list) == 0 {
		list = tags
	}
	list = append([]mbTag(nil), list...)
	sort.SliceStable(list, func(i, j int) bool { return list[i].Count > list[j].Count })
	var out []string
	for _, g := range list {
		if g.Count <= 0 && len(out) > 0 {
			break
		}
		out = append(out, titleCase(g.Name))
		if len(out) == 5 {
			break
		}
	}
	return out
}

// titleCase capitalises genre words: "alternative rock" → "Alternative Rock".
func titleCase(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		if w != "" {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

// Artist looks up an artist by MusicBrainz id; nil when there is none.
func (m *MusicBrainz) Artist(ctx context.Context, id string) (*MusicArtist, error) {
	body, err := m.get(ctx, "artist/"+url.PathEscape(id), url.Values{"inc": {"genres+tags"}})
	if err != nil || len(body) == 0 {
		return nil, err
	}
	var a mbArtist
	if err := json.Unmarshal(body, &a); err != nil {
		return nil, fmt.Errorf("musicbrainz: %w", err)
	}
	return &MusicArtist{ID: a.ID, Name: a.Name, SortName: a.SortName, Genres: topGenres(a.Genres, a.Tags),
		Country: a.Country, Begin: a.LifeSpan.Begin, End: a.LifeSpan.End, Type: a.Type}, nil
}

// luceneQuote quotes a phrase for MusicBrainz's search syntax.
func luceneQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(s) + `"`
}

// FindArtist searches for an artist by name and returns the id of a
// confident match ("" when unsure).
func (m *MusicBrainz) FindArtist(ctx context.Context, name string) (string, error) {
	body, err := m.get(ctx, "artist", url.Values{"query": {"artist:" + luceneQuote(name)}, "limit": {"5"}})
	if err != nil || len(body) == 0 {
		return "", err
	}
	var res struct {
		Artists []mbArtist `json:"artists"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return "", fmt.Errorf("musicbrainz: %w", err)
	}
	want := music.Fold(name)
	for _, a := range res.Artists {
		if a.Score >= 90 && (music.Fold(a.Name) == want || music.Fold(a.SortName) == want) {
			return a.ID, nil
		}
	}
	return "", nil
}

// Album looks up a release group by id; nil when there is none.
func (m *MusicBrainz) Album(ctx context.Context, groupID string) (*MusicAlbum, error) {
	body, err := m.get(ctx, "release-group/"+url.PathEscape(groupID), url.Values{"inc": {"genres+tags+artist-credits"}})
	if err != nil || len(body) == 0 {
		return nil, err
	}
	var g mbReleaseGroup
	if err := json.Unmarshal(body, &g); err != nil {
		return nil, fmt.Errorf("musicbrainz: %w", err)
	}
	return albumOf(g), nil
}

func albumOf(g mbReleaseGroup) *MusicAlbum {
	a := &MusicAlbum{GroupID: g.ID, Title: g.Title, Date: g.FirstReleaseDate, Type: g.PrimaryType,
		Genres: topGenres(g.Genres, g.Tags)}
	if len(g.ArtistCredit) > 0 {
		a.ArtistID = g.ArtistCredit[0].Artist.ID
	}
	return a
}

// ReleaseGroupOf finds the release group of a release (an album's edition,
// as taggers write it).
func (m *MusicBrainz) ReleaseGroupOf(ctx context.Context, releaseID string) (string, error) {
	body, err := m.get(ctx, "release/"+url.PathEscape(releaseID), url.Values{"inc": {"release-groups"}})
	if err != nil || len(body) == 0 {
		return "", err
	}
	var r struct {
		ReleaseGroup struct {
			ID string `json:"id"`
		} `json:"release-group"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return "", fmt.Errorf("musicbrainz: %w", err)
	}
	return r.ReleaseGroup.ID, nil
}

// FindAlbum searches for an album by title and artist and returns a
// confident match (nil when unsure).
func (m *MusicBrainz) FindAlbum(ctx context.Context, title, artist string) (*MusicAlbum, error) {
	q := "releasegroup:" + luceneQuote(title)
	if artist != "" && artist != music.VariousArtists {
		q += " AND artist:" + luceneQuote(artist)
	}
	body, err := m.get(ctx, "release-group", url.Values{"query": {q}, "limit": {"5"}})
	if err != nil || len(body) == 0 {
		return nil, err
	}
	var res struct {
		Groups []mbReleaseGroup `json:"release-groups"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, fmt.Errorf("musicbrainz: %w", err)
	}
	want := music.Fold(title)
	for _, g := range res.Groups {
		if g.Score < 90 || music.Fold(g.Title) != want {
			continue
		}
		if artist != "" && artist != music.VariousArtists && len(g.ArtistCredit) > 0 &&
			music.Fold(g.ArtistCredit[0].Name) != music.Fold(artist) && music.Fold(g.ArtistCredit[0].Artist.Name) != music.Fold(artist) {
			continue
		}
		return albumOf(g), nil
	}
	return nil, nil
}

// HasCover reports whether the Cover Art Archive has a front cover for a
// release group. It has no request limit like MusicBrainz.
func (m *MusicBrainz) HasCover(ctx context.Context, groupID string) (bool, error) {
	cacheKey := "coverart:" + groupID
	if m.cache != nil && !isFresh(ctx) {
		if b, ok, err := m.cache.Get(ctx, cacheKey); err == nil && ok {
			return string(b) == "1", nil
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.coverArt+"/release-group/"+url.PathEscape(groupID), nil)
	if err != nil {
		return false, errors.New("coverart: bad request")
	}
	req.Header.Set("User-Agent", userAgent())
	req.Header.Set("Accept", "application/json")
	resp, err := m.http.Do(req)
	if err != nil {
		return false, fmt.Errorf("coverart: %w", err)
	}
	defer resp.Body.Close()
	var res struct {
		Images []struct {
			Front bool `json:"front"`
		} `json:"images"`
	}
	has := false
	switch resp.StatusCode {
	case http.StatusOK:
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&res); err != nil {
			return false, fmt.Errorf("coverart: %w", err)
		}
		for _, im := range res.Images {
			has = has || im.Front
		}
	case http.StatusNotFound:
	default:
		return false, fmt.Errorf("coverart: HTTP %d", resp.StatusCode)
	}
	if m.cache != nil {
		v := "0"
		if has {
			v = "1"
		}
		_ = m.cache.Put(ctx, cacheKey, []byte(v), mbTTL)
	}
	return has, nil
}

// CoverURL is where the Cover Art Archive serves a release group's front
// cover (it redirects to the image).
func (m *MusicBrainz) CoverURL(groupID string) string {
	return m.coverArt + "/release-group/" + url.PathEscape(groupID) + "/front-500"
}

// Check reaches MusicBrainz with a well-known artist (Radiohead).
func (m *MusicBrainz) Check(ctx context.Context) error {
	_, err := m.Artist(Fresh(ctx), "a74b1b7f-71a5-4011-9441-d0b5e4122711")
	return err
}
