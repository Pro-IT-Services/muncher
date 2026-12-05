package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"muncher/internal/domain"
)

// mediaBrowser reads Jellyfin and Emby (which share their API's shape) with
// an administrator's API key. The key goes only in a request header to the
// address entered, never in a URL; redirects are followed only on the same
// host, every request has a time limit and every answer a size limit.
type mediaBrowser struct {
	kind   string // domain.ImportJellyfin or domain.ImportEmby
	base   string // the checked address, without a trailing slash
	key    string
	client *http.Client
}

// ErrTooLarge means an answer was over MaxPage.
var ErrTooLarge = errors.New("an answer from the server was larger than 16 MiB")

// errKeyRefused means the server did not take the API key.
var errKeyRefused = errors.New("the server refused the API key: use a key made under Dashboard → API keys")

// sourceID is the shape of ids a source may put in a request path.
var sourceID = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// limited fails a read past the limit instead of cutting the answer short.
type limited struct {
	r    io.Reader
	left int64
}

func (l *limited) Read(p []byte) (int, error) {
	if l.left <= 0 {
		var one [1]byte
		if n, _ := l.r.Read(one[:]); n > 0 {
			return 0, ErrTooLarge
		}
		return 0, io.EOF
	}
	if int64(len(p)) > l.left {
		p = p[:l.left]
	}
	n, err := l.r.Read(p)
	l.left -= int64(n)
	return n, err
}

func (s *mediaBrowser) get(ctx context.Context, path string, q url.Values, out any) error {
	u := s.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if s.kind == domain.ImportJellyfin {
		req.Header.Set("Authorization", `MediaBrowser Client="Muncher", Device="Muncher", DeviceId="muncher-import", Version="1", Token="`+s.key+`"`)
	} else {
		req.Header.Set("X-Emby-Token", s.key)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			// The address and the reason; the request's headers are not in it.
			return fmt.Errorf("%s: %w", path, ue.Err)
		}
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return errKeyRefused
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("%s: the server answered %d", path, resp.StatusCode)
	case resp.ContentLength > maxPage:
		return ErrTooLarge
	}
	if err := json.NewDecoder(&limited{r: resp.Body, left: maxPage}).Decode(out); err != nil {
		if errors.Is(err, ErrTooLarge) {
			return ErrTooLarge
		}
		return fmt.Errorf("%s: the answer could not be read: %w", path, err)
	}
	return nil
}

type mbUserData struct {
	PlaybackPositionTicks int64
	PlayCount             int
	IsFavorite            bool
	Likes                 *bool
	LastPlayedDate        string
	Played                bool
}

type mbItem struct {
	ID                string `json:"Id"`
	Name              string
	Type              string
	ProductionYear    int
	IndexNumber       *int
	ParentIndexNumber *int
	SeriesID          string `json:"SeriesId"`
	SeriesName        string
	Path              string
	ProviderIDs       map[string]string `json:"ProviderIds"`
	UserData          *mbUserData
}

type mbPage struct {
	Items            []mbItem
	TotalRecordCount int
}

// The kinds imported, as the API names them.
const itemTypes = "Movie,Episode,Series,Audio"

// mbKind maps the API's item types to Muncher's kinds ("" for the rest).
func mbKind(t string) domain.ItemKind {
	switch t {
	case "Movie":
		return domain.ItemMovie
	case "Series":
		return domain.ItemShow
	case "Episode":
		return domain.ItemEpisode
	case "Audio":
		return domain.ItemTrack
	}
	return ""
}

// mbIDs maps ProviderIds to Muncher's providers.
func mbIDs(kind domain.ItemKind, in map[string]string) map[string]string {
	out := map[string]string{}
	var recording, track string
	for k, v := range in {
		switch strings.ToLower(k) {
		case "tmdb":
			out[domain.ProviderTMDb] = v
		case "imdb":
			out[domain.ProviderIMDb] = v
		case "tvdb":
			out[domain.ProviderTVDB] = v
		case "musicbrainzrecording":
			recording = v
		case "musicbrainztrack":
			track = v
		}
	}
	if kind == domain.ItemTrack {
		// Songs are matched by their MusicBrainz recording only.
		out = map[string]string{}
		if recording == "" {
			recording = track
		}
		if recording != "" {
			out[domain.ProviderMusicBrainz] = recording
		}
	}
	for k, v := range out {
		if v = cleanID(v); v == "" {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return out
}

func (it mbItem) item() *Item {
	kind := mbKind(it.Type)
	out := &Item{ID: it.ID, Kind: kind, Title: clean(it.Name), Year: it.ProductionYear, IDs: mbIDs(kind, it.ProviderIDs)}
	if it.Path != "" && len(it.Path) <= 4096 {
		out.Paths = []string{it.Path}
	}
	if kind == domain.ItemEpisode {
		out.SeriesID, out.SeriesName = it.SeriesID, clean(it.SeriesName)
		if it.ParentIndexNumber != nil && it.IndexNumber != nil {
			out.Season, out.Episode, out.HasNumbers = *it.ParentIndexNumber, *it.IndexNumber, true
		}
	}
	return out
}

// parseDate reads the API's dates ("2024-05-01T20:15:00.0000000Z").
func parseDate(s string) *time.Time {
	if s == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.9999999"} {
		if t, err := time.Parse(layout, s); err == nil {
			if t.Year() < 1971 {
				return nil
			}
			t = t.UTC().Truncate(time.Millisecond)
			return &t
		}
	}
	return nil
}

func (it mbItem) state() State {
	st := State{ItemID: it.ID}
	if d := it.UserData; d != nil {
		st.Played, st.PlayCount, st.Favorite = d.Played, max(d.PlayCount, 0), d.IsFavorite
		if d.PlaybackPositionTicks > 0 {
			st.PositionMs = d.PlaybackPositionTicks / 10_000
		}
		st.LastPlayed = parseDate(d.LastPlayedDate)
		if d.Likes != nil {
			if *d.Likes {
				st.Rating = domain.RatingUp
			} else {
				st.Rating = domain.RatingDown
			}
		}
	}
	return st
}

// itemsPath is where a person's titles are listed.
func (s *mediaBrowser) itemsPath(userID string) (string, url.Values) {
	if s.kind == domain.ImportJellyfin {
		return "/Items", url.Values{"userId": {userID}}
	}
	return "/Users/" + userID + "/Items", url.Values{}
}

// pages reads a list page by page.
func (s *mediaBrowser) pages(ctx context.Context, snap *Snapshot, path string, q url.Values, limit int, each func(mbItem) error) error {
	for start := 0; start < limit; {
		q.Set("StartIndex", strconv.Itoa(start))
		q.Set("Limit", strconv.Itoa(min(PageSize, limit-start)))
		var page mbPage
		if err := s.get(ctx, path, q, &page); err != nil {
			return err
		}
		if err := snap.count(len(page.Items)); err != nil {
			return err
		}
		for _, it := range page.Items {
			if !sourceID.MatchString(it.ID) {
				continue
			}
			if err := each(it); err != nil {
				return err
			}
		}
		start += len(page.Items)
		if len(page.Items) == 0 || start >= page.TotalRecordCount {
			break
		}
	}
	return nil
}

// Fetch reads the server's people and, for each, what they played, are
// part-way through, marked favourite or rated, and their playlists.
func (s *mediaBrowser) Fetch(ctx context.Context, progress func(float64)) (*Snapshot, error) {
	snap := newSnapshot()
	var info struct {
		ID         string `json:"Id"`
		ServerName string
	}
	if err := s.get(ctx, "/System/Info/Public", nil, &info); err != nil {
		return nil, err
	}
	u, _ := url.Parse(s.base)
	snap.Label = u.Host
	snap.SourceKey = s.kind + ":" + strings.ToLower(s.base)
	if id := cleanID(info.ID); id != "" {
		snap.SourceKey = s.kind + ":" + id
	}
	var users []struct {
		ID     string `json:"Id"`
		Name   string
		Policy struct{ IsDisabled bool }
	}
	if err := s.get(ctx, "/Users", nil, &users); err != nil {
		return nil, err
	}
	for _, u := range users {
		if !sourceID.MatchString(u.ID) {
			continue
		}
		if len(snap.Users) >= MaxUsers {
			break
		}
		snap.Users = append(snap.Users, User{ID: u.ID, Name: clean(u.Name), Disabled: u.Policy.IsDisabled})
	}
	for i, u := range snap.Users {
		if err := s.fetchUser(ctx, snap, u.ID); err != nil {
			return nil, err
		}
		if progress != nil {
			progress(float64(i+1) / float64(len(snap.Users)))
		}
	}
	return snap, nil
}

func (s *mediaBrowser) fetchUser(ctx context.Context, snap *Snapshot, userID string) error {
	path, base := s.itemsPath(userID)
	states := map[string]State{}
	var order []string
	keep := func(it mbItem) error {
		item := it.item()
		if item.Kind == "" {
			return nil
		}
		if err := snap.addItem(item); err != nil {
			return err
		}
		st := it.state()
		if prev, ok := states[it.ID]; ok {
			st = combine(prev, st)
		} else {
			order = append(order, it.ID)
		}
		states[it.ID] = st
		return nil
	}
	for _, filter := range []string{"IsPlayed", "IsResumable", "IsFavorite", "Likes", "Dislikes"} {
		q := cloneValues(base)
		q.Set("Recursive", "true")
		q.Set("IncludeItemTypes", itemTypes)
		q.Set("Fields", "ProviderIds,Path")
		q.Set("EnableUserData", "true")
		q.Set("SortBy", "SortName")
		q.Set("Filters", filter)
		if err := s.pages(ctx, snap, path, q, maxItems, keep); err != nil {
			return err
		}
	}
	for _, id := range order {
		snap.States[userID] = append(snap.States[userID], states[id])
	}
	// Playlists, then the shows of episodes, so episodes can be matched by
	// show and number.
	if err := s.fetchPlaylists(ctx, snap, userID); err != nil {
		return err
	}
	return s.fetchShows(ctx, snap, userID)
}

func cloneValues(v url.Values) url.Values {
	out := url.Values{}
	for k, vs := range v {
		out[k] = append([]string(nil), vs...)
	}
	return out
}

func (s *mediaBrowser) fetchShows(ctx context.Context, snap *Snapshot, userID string) error {
	var missing []string
	asked := map[string]bool{}
	for _, it := range snap.Items {
		if it.Kind == domain.ItemEpisode && it.SeriesID != "" && snap.Items[it.SeriesID] == nil && !asked[it.SeriesID] &&
			sourceID.MatchString(it.SeriesID) {
			asked[it.SeriesID] = true
			missing = append(missing, it.SeriesID)
		}
	}
	path, base := s.itemsPath(userID)
	for start := 0; start < len(missing); start += 40 {
		q := cloneValues(base)
		q.Set("Ids", strings.Join(missing[start:min(start+40, len(missing))], ","))
		q.Set("Fields", "ProviderIds,Path")
		var page mbPage
		if err := s.get(ctx, path, q, &page); err != nil {
			return err
		}
		for _, it := range page.Items {
			if it.Type == "Series" && sourceID.MatchString(it.ID) {
				if err := snap.addItem(it.item()); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (s *mediaBrowser) fetchPlaylists(ctx context.Context, snap *Snapshot, userID string) error {
	path, base := s.itemsPath(userID)
	q := cloneValues(base)
	q.Set("Recursive", "true")
	q.Set("IncludeItemTypes", "Playlist")
	q.Set("SortBy", "SortName")
	var lists []Playlist
	err := s.pages(ctx, snap, path, q, maxPlaylistsPerUser, func(it mbItem) error {
		lists = append(lists, Playlist{ID: it.ID, Name: clean(it.Name)})
		return nil
	})
	if err != nil {
		return err
	}
	for i := range lists {
		q := url.Values{"UserId": {userID}, "Fields": {"ProviderIds,Path"}}
		err := s.pages(ctx, snap, "/Playlists/"+lists[i].ID+"/Items", q, domain.MaxPlaylistEntries, func(it mbItem) error {
			// Entries of kinds not imported are kept too: they are skipped and counted.
			if err := snap.addItem(it.item()); err != nil {
				return err
			}
			lists[i].Items = append(lists[i].Items, it.ID)
			return nil
		})
		if err != nil {
			return err
		}
	}
	snap.Playlists[userID] = append(snap.Playlists[userID], lists...)
	return nil
}
