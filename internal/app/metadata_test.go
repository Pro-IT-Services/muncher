package app

import (
	"bytes"
	"image"
	"image/jpeg"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"muncher/internal/metadata/tmdbfake"
)

// waitIdle waits until no job at all is queued or running.
func waitIdle(t *testing.T, c *client) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		var list []map[string]any
		getJSON(t, c, "/api/v1/admin/jobs?limit=50", &list)
		busy := false
		for _, j := range list {
			if j["state"] == "queued" || j["state"] == "running" {
				busy = true
			}
			if j["state"] == "failed" {
				t.Fatalf("job %v failed: %v", j["kind"], j["lastError"])
			}
		}
		if !busy {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("jobs did not finish")
}

type itemPage struct {
	Total int              `json:"total"`
	Items []map[string]any `json:"items"`
}

func TestMetadataAPI(t *testing.T) {
	fake := &tmdbfake.Server{Key: "good-key"}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	fake.ImageBase = srv.URL + "/img"
	t.Setenv("MUNCHER_TMDB_URL", srv.URL+"/3")
	t.Setenv("MUNCHER_TMDB_IMAGE_URL", srv.URL+"/img")
	t.Setenv("MUNCHER_TMDB_KEY", "")

	c, _, stop := setUp(t)
	defer stop()

	// Settings: a rejected key is not stored; the key is never sent back.
	st := c.do("GET", "/api/v1/admin/settings/metadata", nil, 200)
	if st["hasKey"] != false || st["language"] != "en-US" {
		t.Fatalf("settings: %v", st)
	}
	c.do("PUT", "/api/v1/admin/settings/metadata", map[string]any{"language": "en-US", "country": "US", "tmdbKey": "bad-key"}, 422)
	c.do("PUT", "/api/v1/admin/settings/metadata", map[string]any{"language": "english", "country": "US"}, 422)
	c.do("GET", "/api/v1/admin/items/nope/match", nil, 404)

	media := t.TempDir()
	write := func(rel string) {
		p := filepath.Join(media, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("not really a video"), 0o644)
	}
	write("Alien (1979)/Alien (1979).mkv")
	// A poster next to the film is preferred over the provider's.
	var jpg bytes.Buffer
	jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 20, 30)), nil)
	os.WriteFile(filepath.Join(media, "Alien (1979)", "poster.jpg"), jpg.Bytes(), 0o644)
	write("Halloween/Halloween.mkv")
	lib := c.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Movies", "kind": "movie", "paths": []string{media}}, 201)
	libID := lib["id"].(string)
	waitIdle(t, c)

	// Without a key, manual matching explains what is missing.
	var page itemPage
	getJSON(t, c, "/api/v1/libraries/"+libID+"/items", &page)
	ids := map[string]string{}
	for _, it := range page.Items {
		ids[it["title"].(string)] = it["id"].(string)
	}
	c.do("GET", "/api/v1/admin/items/"+ids["Halloween"]+"/match", nil, 409)

	saved := c.do("PUT", "/api/v1/admin/settings/metadata", map[string]any{"language": "en-US", "country": "US", "tmdbKey": "good-key"}, 200)
	if saved["hasKey"] != true || strings.Contains(strings.Join(keys(saved), ","), "tmdbKey") {
		t.Fatalf("saved settings: %v", saved)
	}
	waitIdle(t, c) // the new key queued a full refresh

	getJSON(t, c, "/api/v1/libraries/"+libID+"/items?sort=rating", &page)
	alien := page.Items[0]
	if alien["title"] != "Alien" || alien["posterId"] == nil || alien["backdropId"] == nil {
		t.Fatalf("cards: %+v", page.Items)
	}
	// Local artwork is served from the library; provider artwork is fetched
	// on first use, then from the cache.
	for _, id := range []string{alien["posterId"].(string), alien["backdropId"].(string), alien["backdropId"].(string)} {
		resp, err := c.http.Get(c.base + "/api/v1/images/" + id)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/jpeg" || len(body) == 0 {
			t.Fatalf("image: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
		}
	}
	c.do("GET", "/api/v1/images/nope", nil, 404)

	var detail struct {
		Title       string              `json:"title"`
		Tagline     string              `json:"tagline"`
		MatchState  string              `json:"matchState"`
		Genres      []string            `json:"genres"`
		Cast        []map[string]any    `json:"cast"`
		Crew        []map[string]any    `json:"crew"`
		Collections []map[string]any    `json:"collections"`
		ExternalIDs map[string]string   `json:"externalIds"`
		Locked      []string            `json:"lockedFields"`
	}
	getJSON(t, c, "/api/v1/items/"+ids["Alien"], &detail)
	if detail.MatchState != "matched" || detail.Tagline == "" || len(detail.Genres) != 2 || len(detail.Cast) != 2 ||
		len(detail.Crew) != 1 || len(detail.Collections) != 1 || detail.ExternalIDs["imdb"] != "tt0078748" {
		t.Fatalf("detail: %+v", detail)
	}

	var genres []map[string]any
	getJSON(t, c, "/api/v1/libraries/"+libID+"/genres", &genres)
	if len(genres) != 2 {
		t.Fatalf("genres: %v", genres)
	}
	getJSON(t, c, "/api/v1/libraries/"+libID+"/items?genre=Horror", &page)
	if page.Total != 1 {
		t.Fatalf("genre filter: %+v", page)
	}

	var found struct {
		Items  []map[string]any `json:"items"`
		People []map[string]any `json:"people"`
	}
	getJSON(t, c, "/api/v1/search?q=ali", &found)
	if len(found.Items) != 1 || found.Items[0]["title"] != "Alien" {
		t.Fatalf("search: %+v", found)
	}
	getJSON(t, c, "/api/v1/search?q=sigourney", &found)
	if len(found.People) != 1 {
		t.Fatalf("people search: %+v", found)
	}
	person := c.do("GET", "/api/v1/people/"+found.People[0]["id"].(string), nil, 200)
	if person["name"] != "Sigourney Weaver" || len(person["items"].([]any)) != 1 {
		t.Fatalf("person: %v", person)
	}
	coll := c.do("GET", "/api/v1/collections/"+detail.Collections[0]["id"].(string), nil, 200)
	if coll["title"] != "Alien Collection" || len(coll["items"].([]any)) != 1 {
		t.Fatalf("collection: %v", coll)
	}

	// Edits are locked against refreshes.
	c.do("PATCH", "/api/v1/admin/items/"+ids["Alien"], map[string]any{"title": "Vetřelec", "genres": []string{"Horor"}}, 204)
	c.do("PATCH", "/api/v1/admin/items/"+ids["Alien"], map[string]any{"unlock": []string{"rating"}}, 422)
	c.do("PATCH", "/api/v1/admin/items/"+ids["Alien"], map[string]any{"year": 1200}, 422)
	c.do("POST", "/api/v1/admin/items/"+ids["Alien"]+"/refresh", nil, 202)
	waitIdle(t, c)
	getJSON(t, c, "/api/v1/items/"+ids["Alien"], &detail)
	if detail.Title != "Vetřelec" || len(detail.Genres) != 1 || len(detail.Locked) != 2 {
		t.Fatalf("after locked refresh: %+v", detail)
	}

	// Choosing a different poster.
	var imgs []map[string]any
	getJSON(t, c, "/api/v1/admin/items/"+ids["Alien"]+"/images", &imgs)
	var other string
	for _, m := range imgs {
		if m["kind"] == "poster" && m["selected"] == false {
			other = m["id"].(string)
		}
	}
	if other == "" {
		t.Fatalf("no alternative poster: %v", imgs)
	}
	c.do("PUT", "/api/v1/admin/items/"+ids["Alien"]+"/images/backdrop", map[string]any{"imageId": other}, 422)
	c.do("PUT", "/api/v1/admin/items/"+ids["Alien"]+"/images/poster", map[string]any{"imageId": other}, 204)
	getJSON(t, c, "/api/v1/libraries/"+libID+"/items?genre=Horor", &page)
	if page.Items[0]["posterId"] != other {
		t.Fatalf("poster choice: %v", page.Items[0])
	}

	// Manual matching of an ambiguous title, then undoing it.
	var cands []map[string]any
	getJSON(t, c, "/api/v1/admin/items/"+ids["Halloween"]+"/match", &cands)
	if len(cands) != 3 {
		t.Fatalf("candidates: %v", cands)
	}
	c.do("POST", "/api/v1/admin/items/"+ids["Halloween"]+"/match", map[string]any{"tmdbId": "abc"}, 422)
	res := c.do("POST", "/api/v1/admin/items/"+ids["Halloween"]+"/match", map[string]any{"tmdbId": "948"}, 200)
	if res["id"] != ids["Halloween"] {
		t.Fatalf("match result: %v", res)
	}
	m := c.do("GET", "/api/v1/items/"+ids["Halloween"], nil, 200)
	if m["matchState"] != "manual" || m["year"] != float64(1978) {
		t.Fatalf("manual match: %v", m)
	}
	c.do("DELETE", "/api/v1/admin/items/"+ids["Halloween"]+"/match", nil, 200)
	m = c.do("GET", "/api/v1/items/"+ids["Halloween"], nil, 200)
	if m["matchState"] != "unmatched" || m["year"] != nil {
		t.Fatalf("unmatch: %v", m)
	}
	c.do("POST", "/api/v1/admin/libraries/"+libID+"/refresh-metadata?all=true", nil, 202)
	waitIdle(t, c)
}

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
