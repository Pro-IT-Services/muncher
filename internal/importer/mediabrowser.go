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

// open asks the server and returns the answer's body, limited to maxPage.
func (s *mediaBrowser) open(ctx context.Context, path string, q url.Values) (io.ReadCloser, error) {
	u := s.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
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
			return nil, fmt.Errorf("%s: %w", path, ue.Err)
		}
		return nil, err
	}
	fail := func(err error) (io.ReadCloser, error) {
		resp.Body.Close()
		return nil, err
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fail(errKeyRefused)
	case resp.StatusCode != http.StatusOK:
		return fail(fmt.Errorf("%s: the server answered %d", path, resp.StatusCode))
	case resp.ContentLength > maxPage:
		return fail(ErrTooLarge)
	}
	return struct {
		io.Reader
		io.Closer
	}{&limited{r: resp.Body, left: maxPage}, resp.Body}, nil
}

// unreadable is the error of an answer that could not be decoded.
func unreadable(path string, err error) error {
	if errors.Is(err, ErrTooLarge) {
		return ErrTooLarge
	}
	return fmt.Errorf("%s: the answer could not be read: %w", path, err)
}

// get reads a small answer whole.
func (s *mediaBrowser) get(ctx context.Context, path string, q url.Values, out any) error {
	body, err := s.open(ctx, path, q)
	if err != nil {
		return err
	}
	defer body.Close()
	if err := json.NewDecoder(body).Decode(out); err != nil {
		return unreadable(path, err)
	}
	return nil
}

// errBadID means the server listed something without a usable id, which a
// real Jellyfin or Emby server never does.
var errBadID = errors.New("the server listed entries without valid ids")

// expect reads the opening of an object or a list.
func expect(dec *json.Decoder, want json.Delim) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := tok.(json.Delim); !ok || d != want {
		return fmt.Errorf("%q expected", string(want))
	}
	return nil
}

// skip reads past one value without keeping it.
func skip(dec *json.Decoder) error {
	depth := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		if d, ok := tok.(json.Delim); ok {
			if d == '[' || d == '{' {
				depth++
			} else {
				depth--
			}
		}
		if depth == 0 {
			return nil
		}
	}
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
	if it.Path != "" && len(it.Path) <= maxPath {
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

// page reads one page of a list ({"Items": [...], "TotalRecordCount": n})
// one element at a time, so only one is held while it is decoded. Each is
// counted against the run's budget as it is read, and reading stops after
// limit elements whatever the server sends. It returns how many elements
// were read and the total the server named (-1: none before reading stopped).
func (s *mediaBrowser) page(ctx context.Context, snap *Snapshot, path string, q url.Values, limit int, each func(mbItem) error) (int, int, error) {
	body, err := s.open(ctx, path, q)
	if err != nil {
		return 0, 0, err
	}
	defer body.Close()
	dec := json.NewDecoder(body)
	n, total, valid := 0, -1, 0
	bad := func(err error) (int, int, error) { return n, total, unreadable(path, err) }
	if err := expect(dec, '{'); err != nil {
		return bad(err)
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return bad(err)
		}
		switch tok {
		case "Items":
			if err := expect(dec, '['); err != nil {
				return bad(err)
			}
			for dec.More() {
				if n >= limit {
					// More than asked for: the rest is not read.
					return n, total, onlyBad(n, valid)
				}
				var it mbItem
				if err := dec.Decode(&it); err != nil {
					return bad(err)
				}
				n++
				if err := snap.count(1); err != nil {
					return n, total, err
				}
				if !sourceID.MatchString(it.ID) {
					continue // never put in a request path; left out
				}
				valid++
				if err := each(it); err != nil {
					return n, total, err
				}
			}
			if _, err := dec.Token(); err != nil {
				return bad(err)
			}
			if err := onlyBad(n, valid); err != nil {
				return n, total, err
			}
		case "TotalRecordCount":
			if err := dec.Decode(&total); err != nil {
				return bad(err)
			}
		default:
			if err := skip(dec); err != nil {
				return bad(err)
			}
		}
	}
	return n, total, nil
}

// onlyBad fails a page whose entries all lack a usable id: a real server
// sends none of those, and a page full of them ({}, {}, …) ends the run at
// once instead of being paged through.
func onlyBad(n, valid int) error {
	if n > 0 && valid == 0 {
		return errBadID
	}
	return nil
}

// pages reads a list page by page, at most limit elements in all.
func (s *mediaBrowser) pages(ctx context.Context, snap *Snapshot, path string, q url.Values, limit int, each func(mbItem) error) error {
	for start := 0; start < limit; {
		asked := min(PageSize, limit-start)
		q.Set("StartIndex", strconv.Itoa(start))
		q.Set("Limit", strconv.Itoa(asked))
		n, total, err := s.page(ctx, snap, path, q, asked, each)
		if err != nil {
			return err
		}
		start += n
		// A short page ends the list unless the server said there is more.
		if n == 0 || (total >= 0 && start >= total) || (total < 0 && n < asked) {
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
	if err := s.users(ctx, snap); err != nil {
		return nil, err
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
		_, _, err := s.page(ctx, snap, path, q, 40, func(it mbItem) error {
			if it.Type != "Series" {
				return nil
			}
			return snap.addItem(it.item())
		})
		if err != nil {
			return err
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
		name := clean(it.Name)
		lists = append(lists, Playlist{ID: it.ID, Name: name})
		return snap.text(len(it.ID) + len(name))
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
			return snap.text(len(it.ID))
		})
		if err != nil {
			return err
		}
	}
	snap.Playlists[userID] = append(snap.Playlists[userID], lists...)
	return nil
}

// users reads the server's people one at a time, at most MaxUsers.
func (s *mediaBrowser) users(ctx context.Context, snap *Snapshot) error {
	body, err := s.open(ctx, "/Users", nil)
	if err != nil {
		return err
	}
	defer body.Close()
	dec := json.NewDecoder(body)
	if err := expect(dec, '['); err != nil {
		return unreadable("/Users", err)
	}
	bad := 0
	for dec.More() && len(snap.Users) < MaxUsers {
		var u struct {
			ID     string `json:"Id"`
			Name   string
			Policy struct{ IsDisabled bool }
		}
		if err := dec.Decode(&u); err != nil {
			return unreadable("/Users", err)
		}
		if !sourceID.MatchString(u.ID) {
			// Never put in a request path: left out, and a list of
			// nothing else ends the run.
			if bad++; bad > MaxUsers {
				return errBadID
			}
			continue
		}
		name := clean(u.Name)
		if err := snap.text(len(name)); err != nil {
			return err
		}
		snap.Users = append(snap.Users, User{ID: u.ID, Name: name, Disabled: u.Policy.IsDisabled})
	}
	return nil
}
