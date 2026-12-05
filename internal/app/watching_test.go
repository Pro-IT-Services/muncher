package app

import (
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"muncher/internal/metadata/tmdbfake"
)

// TestHomeAndWatching walks Next Up, hiding from Continue Watching, the
// watchlist (library and TMDb titles), thumbs, hidden spoilers and missing
// episodes, as two people and a Jellyfin app; every route acts on the
// signed-in person only and answers 404 for what they may not see.
func TestHomeAndWatching(t *testing.T) {
	fake := &tmdbfake.Server{Key: "good-key"}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	fake.ImageBase = srv.URL + "/img"
	t.Setenv("MUNCHER_TMDB_URL", srv.URL+"/3")
	t.Setenv("MUNCHER_TMDB_IMAGE_URL", srv.URL+"/img")
	for _, k := range []string{"MUNCHER_TMDB_KEY", "MUNCHER_OMDB_KEY", "MUNCHER_FANART_KEY"} {
		t.Setenv(k, "")
	}
	t.Setenv("MUNCHER_JELLYFIN_LISTEN", "127.0.0.1:0")
	owner, _, stop := setUp(t)
	defer stop()
	owner.do("PUT", "/api/v1/admin/settings/metadata", map[string]any{"language": "en-US", "country": "US", "tmdbKey": "good-key"}, 200)

	media := t.TempDir()
	put := func(rel string) {
		p := filepath.Join(media, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("not really a video "+rel), 0o644)
	}
	put("Movies/Alien (1979)/Alien (1979).mkv")
	for _, e := range []string{"01", "02"} {
		put("TV/Lost/Season 01/Lost - S01E" + e + ".mkv")
	}
	movieLib := owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Movies", "kind": "movie", "paths": []string{filepath.Join(media, "Movies")}}, 201)["id"].(string)
	showLib := owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "TV", "kind": "show", "paths": []string{filepath.Join(media, "TV")}}, 201)["id"].(string)
	waitIdle(t, owner)
	alienID := idsByTitle(t, owner, movieLib)["Alien"]
	lostID := idsByTitle(t, owner, showLib)["Lost"]
	if alienID == "" || lostID == "" {
		t.Fatalf("library: alien %q lost %q", alienID, lostID)
	}
	var seasons []map[string]any
	getJSON(t, owner, "/api/v1/items/"+lostID+"/children", &seasons)
	var eps []map[string]any
	getJSON(t, owner, "/api/v1/items/"+seasons[0]["id"].(string)+"/children", &eps)
	if len(eps) != 2 {
		t.Fatalf("episodes: %v", eps)
	}
	ep1, ep2 := eps[0]["id"].(string), eps[1]["id"].(string)

	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "alice", "password": "alices long passphrase"}, 201)
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "bob", "password": "bobs long passphrase"}, 201)
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "kid", "password": "kids long passphrase", "role": "child",
		"maxAge": 10, "blockUnrated": true}, 201)
	alice := signIn(t, owner, "alice", "alices long passphrase")
	bob := signIn(t, owner, "bob", "bobs long passphrase")
	kid := signIn(t, owner, "kid", "kids long passphrase")

	row := func(c *client) map[string]bool { // card id → is Next Up
		t.Helper()
		var home struct {
			ContinueWatching []map[string]any `json:"continueWatching"`
		}
		getJSON(t, c, "/api/v1/home", &home)
		out := map[string]bool{}
		for _, card := range home.ContinueWatching {
			out[card["id"].(string)], _ = card["nextUp"].(bool)
		}
		return out
	}

	// ── Next Up, hiding and undoing ──
	if r := row(alice); len(r) != 0 {
		t.Fatalf("nothing watched yet: %v", r)
	}
	alice.do("POST", "/api/v1/items/"+ep1+"/played", map[string]any{"played": true}, 204)
	if r := row(alice); len(r) != 1 || !r[ep2] {
		t.Fatalf("next up after episode 1: %v", r)
	}
	if r := row(bob); len(r) != 0 {
		t.Fatalf("another person's history leaked: %v", r)
	}

	jfBase := "http://" + owner.do("GET", "/api/v1/admin/settings/jellyfin", nil, 200)["address"].(string)
	jf := &jfClient{t: t, base: jfBase, app: "Findroid", device: "Pixel 8", deviceID: "pixel-1"}
	jf.token = jf.do("POST", "/Users/AuthenticateByName", map[string]any{"Username": "alice", "Pw": "alices long passphrase"}, 200)["AccessToken"].(string)
	nextUp := func() int { return len(jf.do("GET", "/Shows/NextUp", nil, 200)["Items"].([]any)) }
	if nextUp() != 1 {
		t.Fatal("Jellyfin Next Up should list the next episode")
	}

	alice.do("PUT", "/api/v1/items/"+ep2+"/continue-hidden", map[string]any{"hidden": true}, 200) // an episode stands for its show
	if r := row(alice); len(r) != 0 {
		t.Fatalf("hidden: %v", r)
	}
	if nextUp() != 0 {
		t.Fatal("Jellyfin Next Up shows a hidden title")
	}
	if d := alice.do("GET", "/api/v1/items/"+lostID, nil, 200); d["userData"].(map[string]any)["hiddenFromContinue"] != true {
		t.Fatalf("show page: %v", d["userData"])
	}
	if d := bob.do("GET", "/api/v1/items/"+lostID, nil, 200); d["userData"].(map[string]any)["hiddenFromContinue"] == true {
		t.Fatal("hiding is per person")
	}
	alice.do("PUT", "/api/v1/items/"+lostID+"/continue-hidden", map[string]any{"hidden": false}, 200) // undo; progress was kept
	if r := row(alice); len(r) != 1 || !r[ep2] {
		t.Fatalf("after undo: %v", r)
	}
	// Playing a hidden title shows it again.
	alice.do("PUT", "/api/v1/items/"+lostID+"/continue-hidden", map[string]any{"hidden": true}, 200)
	alice.do("POST", "/api/v1/items/"+ep2+"/progress", map[string]any{"positionMs": 600000, "durationMs": 3000000}, 200)
	if r := row(alice); r[ep2] != false || len(r) != 1 {
		t.Fatalf("started again, in progress rather than Next Up: %v", r)
	}
	if got := len(jf.do("GET", "/UserItems/Resume", nil, 200)["Items"].([]any)); got != 1 {
		t.Fatalf("Jellyfin resume: %d", got)
	}
	alice.do("PUT", "/api/v1/items/"+lostID+"/continue-hidden", map[string]any{"hidden": true}, 200)
	if got := len(jf.do("GET", "/UserItems/Resume", nil, 200)["Items"].([]any)); got != 0 {
		t.Fatalf("Jellyfin resume shows a hidden title: %d", got)
	}
	alice.do("PUT", "/api/v1/items/"+lostID+"/continue-hidden", map[string]any{"hidden": false}, 200)

	// ── access: 404 for what a person may not see, nothing on other people ──
	for _, id := range []string{alienID, lostID, "no-such-item"} {
		kid.do("PUT", "/api/v1/items/"+id+"/continue-hidden", map[string]any{"hidden": true}, 404)
		kid.do("PUT", "/api/v1/items/"+id+"/rating", map[string]any{"rating": 1}, 404)
		kid.do("PUT", "/api/v1/items/"+id+"/watchlist", map[string]any{"watchlist": true}, 404)
		kid.do("GET", "/api/v1/items/"+id+"/missing-episodes", nil, 404)
	}
	kid.do("PUT", "/api/v1/watchlist/tmdb/movie/348", nil, 403) // children may not discover by default
	if w := kid.do("GET", "/api/v1/watchlist", nil, 200); len(w["items"].([]any)) != 0 {
		t.Fatalf("kid watchlist: %v", w)
	}

	// ── thumbs ──
	alice.do("PUT", "/api/v1/items/"+alienID+"/rating", map[string]any{"rating": 2}, 422)
	alice.do("PUT", "/api/v1/items/"+alienID+"/rating", map[string]any{"rating": 1}, 200)
	if d := alice.do("GET", "/api/v1/items/"+alienID, nil, 200); d["userData"].(map[string]any)["rating"] != float64(1) {
		t.Fatalf("rating: %v", d["userData"])
	}
	if d := bob.do("GET", "/api/v1/items/"+alienID, nil, 200); d["userData"].(map[string]any)["rating"] == float64(1) {
		t.Fatal("thumbs are per person")
	}
	if d := jf.do("GET", "/Users/Me", nil, 200); d["Id"] == nil {
		t.Fatal("user")
	}
	alice.do("PUT", "/api/v1/items/"+alienID+"/rating", map[string]any{"rating": 0}, 200)
	if d := alice.do("GET", "/api/v1/items/"+alienID, nil, 200); d["userData"].(map[string]any)["rating"] != float64(0) {
		t.Fatalf("cleared rating: %v", d["userData"])
	}

	// Jellyfin: Likes and UserRating follow the thumb.
	uid := jf.do("GET", "/Users/Me", nil, 200)["Id"].(string)
	jf.do("POST", "/Users/"+uid+"/Items/"+alienID+"/Rating?Likes=false", nil, 200)
	if d := alice.do("GET", "/api/v1/items/"+alienID, nil, 200); d["userData"].(map[string]any)["rating"] != float64(-1) {
		t.Fatalf("Jellyfin dislike: %v", d["userData"])
	}
	jf.do("DELETE", "/Users/"+uid+"/Items/"+alienID+"/Rating", nil, 200)
	if d := alice.do("GET", "/api/v1/items/"+alienID, nil, 200); d["userData"].(map[string]any)["rating"] != float64(0) {
		t.Fatalf("Jellyfin cleared: %v", d["userData"])
	}

	// ── watchlist: a library title, and a TMDb title that arrives later ──
	alice.do("PUT", "/api/v1/items/"+alienID+"/watchlist", map[string]any{"watchlist": true}, 200)
	alice.do("PUT", "/api/v1/watchlist/tmdb/movie/notanumber", nil, 404)
	alice.do("PUT", "/api/v1/watchlist/tmdb/movie/-5", nil, 404)
	alice.do("PUT", "/api/v1/watchlist/tmdb/music/329865", nil, 404)
	alice.do("PUT", "/api/v1/watchlist/tmdb/movie/329865", nil, 200) // Arrival: not in the library yet
	alice.do("PUT", "/api/v1/watchlist/tmdb/movie/329865", nil, 200) // twice is one entry
	listed := func(c *client) (lib, waiting int) {
		t.Helper()
		for _, e := range c.do("GET", "/api/v1/watchlist", nil, 200)["items"].([]any) {
			m := e.(map[string]any)
			if m["card"] != nil {
				lib++
			} else if m["tmdbId"] != nil {
				waiting++
			}
		}
		return
	}
	if lib, waiting := listed(alice); lib != 1 || waiting != 1 {
		t.Fatalf("alice watchlist: %d library, %d waiting", lib, waiting)
	}
	if lib, waiting := listed(bob); lib+waiting != 0 {
		t.Fatalf("bob sees alice's watchlist: %d %d", lib, waiting)
	}

	put("Movies/Arrival (2016)/Arrival (2016).mkv")
	owner.do("POST", "/api/v1/admin/libraries/"+movieLib+"/scan", nil, 202)
	waitIdle(t, owner)
	if lib, waiting := listed(alice); lib != 2 || waiting != 0 {
		t.Fatalf("after arrival: %d library, %d waiting", lib, waiting)
	}
	notes := fmt.Sprint(alice.do("GET", "/api/v1/me/notifications", nil, 200))
	if !strings.Contains(notes, "On your watchlist: Arrival") {
		t.Fatalf("no arrival notification: %s", notes)
	}
	if n := fmt.Sprint(bob.do("GET", "/api/v1/me/notifications", nil, 200)); strings.Contains(n, "On your watchlist") {
		t.Fatalf("another person was told: %s", n)
	}
	alice.do("DELETE", "/api/v1/watchlist/tmdb/movie/329865", nil, 204)
	alice.do("PUT", "/api/v1/items/"+alienID+"/watchlist", map[string]any{"watchlist": false}, 200)
	if lib, waiting := listed(alice); lib+waiting != 0 {
		t.Fatalf("removed: %d %d", lib, waiting)
	}

	// ── hidden spoilers and missing episodes: off until a person turns them on ──
	prefs := func(c *client, body map[string]any) {
		body["audioLanguage"], body["subtitleLanguage"], body["subtitleMode"] = "", "", "forced"
		c.do("PUT", "/api/v1/me/prefs", body, 200)
	}
	title := func(c *client, id string) (string, bool) {
		d := c.do("GET", "/api/v1/items/"+id, nil, 200)
		s, _ := d["spoiler"].(bool)
		return d["title"].(string), s
	}
	plain, spoiled := title(alice, ep2)
	if spoiled || strings.HasPrefix(plain, "Episode ") && plain != eps[1]["title"] {
		t.Fatalf("spoilers are off by default: %q", plain)
	}
	if m := alice.do("GET", "/api/v1/items/"+lostID+"/missing-episodes", nil, 200); m["enabled"] != false {
		t.Fatalf("missing episodes off by default: %v", m)
	}
	prefs(alice, map[string]any{"hideSpoilers": true, "showMissingEpisodes": true})
	// Episode 2 is started but not watched; episode 1 is watched.
	if got, sp := title(alice, ep2); !sp || got != "Episode 2" {
		t.Fatalf("unwatched episode: %q spoiler %v", got, sp)
	}
	if d := alice.do("GET", "/api/v1/items/"+ep2, nil, 200); d["stillId"] != nil || d["backdropId"] != nil || d["overview"] != "" {
		t.Fatalf("a held-back episode sends pictures or text: %v", d)
	}
	var kids []map[string]any
	getJSON(t, alice, "/api/v1/items/"+seasons[0]["id"].(string)+"/children", &kids)
	for _, c := range kids {
		if c["id"] == ep2 && (c["spoiler"] != true || c["backdropId"] != nil || c["title"] != "Episode 2") {
			t.Fatalf("held-back episode card: %v", c)
		}
	}
	if _, sp := title(alice, ep1); sp {
		t.Fatal("a watched episode is not held back")
	}
	if _, sp := title(bob, ep2); sp {
		t.Fatal("spoiler setting is per person")
	}
	m := alice.do("GET", "/api/v1/items/"+lostID+"/missing-episodes", nil, 200)
	if m["enabled"] != true || len(m["seasons"].([]any)) != 2 { // S01E03 and all of season 2
		t.Fatalf("missing episodes: %v", m)
	}
	if bm := bob.do("GET", "/api/v1/items/"+lostID+"/missing-episodes", nil, 200); bm["enabled"] != false {
		t.Fatalf("missing episodes are per person: %v", bm)
	}
}
