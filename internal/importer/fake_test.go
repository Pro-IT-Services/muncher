package importer

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"muncher/internal/domain"
)

// fakeServer answers like Jellyfin or Emby: the API key only in its header,
// people, their titles by filter, page by page, and playlists.
type fakeServer struct {
	t      *testing.T
	kind   string
	key    string
	id     string
	srv    *httptest.Server
	users  []map[string]any
	items  map[string][]mbItem // by user
	series map[string]mbItem
	lists  map[string][]mbItem // by user: playlists
	listed map[string][]mbItem // by playlist id: entries
	// pageMax makes the server answer fewer titles than asked for.
	pageMax int
	// handle, when set, answers first (true: it answered).
	handle func(http.ResponseWriter, *http.Request) bool

	mu   sync.Mutex
	seen []*http.Request
}

func newFake(t *testing.T, kind, key string) *fakeServer {
	f := &fakeServer{t: t, kind: kind, key: key, id: "a1b2c3d4" + kind, items: map[string][]mbItem{},
		series: map[string]mbItem{}, lists: map[string][]mbItem{}, listed: map[string][]mbItem{}, pageMax: 2}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeServer) authorized(r *http.Request) bool {
	if f.kind == domain.ImportJellyfin {
		return strings.Contains(r.Header.Get("Authorization"), `Token="`+f.key+`"`)
	}
	return r.Header.Get("X-Emby-Token") == f.key
}

func (f *fakeServer) page(w http.ResponseWriter, r *http.Request, all []mbItem) {
	q := r.URL.Query()
	start, _ := strconv.Atoi(q.Get("StartIndex"))
	limit, _ := strconv.Atoi(q.Get("Limit"))
	if limit <= 0 || limit > PageSize {
		f.t.Errorf("page of %d asked for", limit)
		limit = PageSize
	}
	limit = min(limit, f.pageMax)
	out := []mbItem{}
	if start < len(all) {
		out = all[start:min(start+limit, len(all))]
	}
	json.NewEncoder(w).Encode(map[string]any{"Items": out, "TotalRecordCount": len(all)})
}

func (f *fakeServer) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.seen = append(f.seen, r.Clone(r.Context()))
	f.mu.Unlock()
	if f.handle != nil && f.handle(w, r) {
		return
	}
	if r.URL.Path == "/System/Info/Public" {
		json.NewEncoder(w).Encode(map[string]any{"Id": f.id, "ServerName": "Den"})
		return
	}
	if !f.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	q := r.URL.Query()
	switch {
	case r.URL.Path == "/Users":
		json.NewEncoder(w).Encode(f.users)
		return
	case strings.HasPrefix(r.URL.Path, "/Playlists/") && strings.HasSuffix(r.URL.Path, "/Items"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/Playlists/"), "/Items")
		f.page(w, r, f.listed[id])
		return
	}
	user := ""
	if f.kind == domain.ImportJellyfin && r.URL.Path == "/Items" {
		user = q.Get("userId")
	} else if rest, ok := strings.CutPrefix(r.URL.Path, "/Users/"); ok && f.kind == domain.ImportEmby {
		user, _ = strings.CutSuffix(rest, "/Items")
	}
	if user == "" {
		http.NotFound(w, r)
		return
	}
	if ids := q.Get("Ids"); ids != "" {
		var out []mbItem
		for _, id := range strings.Split(ids, ",") {
			if s, ok := f.series[id]; ok {
				out = append(out, s)
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"Items": out, "TotalRecordCount": len(out)})
		return
	}
	if q.Get("IncludeItemTypes") == "Playlist" {
		f.page(w, r, f.lists[user])
		return
	}
	if q.Get("IncludeItemTypes") != itemTypes || q.Get("Recursive") != "true" || !strings.Contains(q.Get("Fields"), "ProviderIds") {
		f.t.Errorf("titles asked for with %v", q)
	}
	var out []mbItem
	for _, it := range f.items[user] {
		d := it.UserData
		if d == nil {
			continue
		}
		keep := false
		switch q.Get("Filters") {
		case "IsPlayed":
			keep = d.Played
		case "IsResumable":
			keep = d.PlaybackPositionTicks > 0
		case "IsFavorite":
			keep = d.IsFavorite
		case "Likes":
			keep = d.Likes != nil && *d.Likes
		case "Dislikes":
			keep = d.Likes != nil && !*d.Likes
		default:
			f.t.Errorf("filter %q", q.Get("Filters"))
		}
		if keep {
			out = append(out, it)
		}
	}
	f.page(w, r, out)
}

// requests returns what the server was asked, for checks.
func (f *fakeServer) requests() []*http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.seen)
}

func bptr(b bool) *bool { return &b }
func iptr(n int) *int   { return &n }
