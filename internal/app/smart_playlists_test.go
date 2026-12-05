package app

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"muncher/internal/testmedia"
)

// TestSmartPlaylists: rules over songs through the web API (made, checked,
// edited, previewed, played, kept private) and the same playlist read-only
// through the Jellyfin-compatible API.
func TestSmartPlaylists(t *testing.T) {
	testmedia.Require(t)
	t.Setenv("MUNCHER_JELLYFIN_LISTEN", "127.0.0.1:0")
	t.Setenv("MUNCHER_TMDB_KEY", "")
	t.Setenv("MUNCHER_MUSICBRAINZ_URL", "http://127.0.0.1:1/ws/2") // no internet in tests
	owner, dataDir, stop := setUp(t)
	defer stop()
	base := "http://" + owner.do("GET", "/api/v1/admin/settings/jellyfin", nil, 200)["address"].(string)

	media := t.TempDir()
	song := func(dir, file, artist, album, title, genre, year string, hz int) {
		testmedia.MakeAudio(t, filepath.Join(media, dir, file), testmedia.AudioOptions{Seconds: 1, Hz: hz,
			Tags: map[string]string{"artist": artist, "album_artist": artist, "album": album, "title": title, "genre": genre,
				"date": year, "track": "1"}})
	}
	song("Radiohead/OK Computer", "01.flac", "Radiohead", "OK Computer", "Airbag", "Rock", "1997", 440)
	song("Radiohead/OK Computer", "02.flac", "Radiohead", "OK Computer", "Lucky", "Rock", "1997", 330)
	song("Bjork/Homogenic", "01.flac", "Bjork", "Homogenic", "Hunter", "Electronic", "1997", 550)
	lib := owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Music", "kind": "music", "paths": []string{media}}, 201)["id"].(string)
	_ = lib
	waitIdle(t, owner)

	titles := func(pl map[string]any) string {
		t.Helper()
		var out []string
		tracks, _ := pl["tracks"].([]any)
		for _, tr := range tracks {
			out = append(out, tr.(map[string]any)["title"].(string))
		}
		return strings.Join(out, ",")
	}
	smart := func(sort string, rules ...map[string]any) map[string]any {
		return map[string]any{"match": "all", "sort": sort, "rules": rules}
	}
	rule := func(field, op string, v any) map[string]any {
		return map[string]any{"field": field, "op": op, "value": v}
	}

	// Made from rules, evaluated on read, with no entries of its own.
	pl := owner.do("POST", "/api/v1/playlists", map[string]any{"name": "Rock", "smart": smart("title", rule("genre", "is", "rock"))}, 201)
	id := pl["id"].(string)
	if pl["count"] != 2.0 || titles(pl) != "Airbag,Lucky" || pl["smart"] == nil || pl["smart"].(map[string]any)["kind"] != "song" {
		t.Fatalf("smart playlist: %v", pl)
	}
	for _, tr := range pl["tracks"].([]any) {
		if tr.(map[string]any)["entryId"] != nil {
			t.Fatalf("a smart playlist's track has an entry: %v", tr)
		}
	}
	if pl["durationMs"].(float64) <= 0 {
		t.Fatalf("no length: %v", pl)
	}

	// Rules that cannot be used are refused, whatever they say.
	bad := func(want int, body map[string]any) map[string]any {
		return owner.do("POST", "/api/v1/playlists", body, want)
	}
	many := []map[string]any{}
	for i := 0; i < 21; i++ {
		many = append(many, rule("genre", "is", "rock"))
	}
	for _, r := range []map[string]any{
		rule("title; DROP TABLE items", "is", "x"), rule("genre", "regex", "x"), rule("year", "gt", "1990"),
		rule("year", "gt", 1990.5), rule("genre", "is", strings.Repeat("x", 201)), rule("genre", "is", ""),
		rule("favorite", "is", "true"), rule("password_hash", "is", "x"),
	} {
		got := bad(422, map[string]any{"name": "Bad", "smart": smart("title", r)})
		if got["error"].(map[string]any)["code"] != "invalid_rules" {
			t.Fatalf("%v: %v", r, got)
		}
	}
	bad(422, map[string]any{"name": "Bad", "smart": smart("title", many...)})
	bad(422, map[string]any{"name": "Bad", "smart": smart("id; DROP TABLE items")})
	bad(422, map[string]any{"name": "Bad", "smart": map[string]any{"kind": "movie"}})
	bad(422, map[string]any{"name": "Bad", "smart": map[string]any{"limit": map[string]any{"count": 5001}}})
	bad(422, map[string]any{"name": "Bad", "smart": map[string]any{"limit": map[string]any{"count": 5, "minutes": 5}}})
	bad(422, map[string]any{"name": "Bad", "itemIds": []string{id}, "smart": smart("title")})
	bad(400, map[string]any{"name": "Bad", "smart": map[string]any{"rules": []any{}, "sql": "1=1"}})
	// A value that looks like SQL is just text that matches nothing.
	inj := owner.do("POST", "/api/v1/playlists", map[string]any{"name": "Injection",
		"smart": smart("title", rule("album", "contains", "'; DROP TABLE items; --"))}, 201)
	if inj["count"] != 0.0 {
		t.Fatalf("injection matched: %v", inj)
	}
	if got := decodeList(t, owner, "/api/v1/libraries"); len(got) != 1 {
		t.Fatalf("libraries after injection: %v", got)
	}
	owner.do("DELETE", "/api/v1/playlists/"+inj["id"].(string), nil, 204)

	// It follows the person's own plays: a played song leaves "not played".
	fresh := owner.do("POST", "/api/v1/playlists", map[string]any{"name": "Unplayed",
		"smart": smart("title", rule("play_count", "eq", 0))}, 201)
	freshID := fresh["id"].(string)
	if titles(fresh) != "Airbag,Hunter,Lucky" {
		t.Fatalf("unplayed: %v", titles(fresh))
	}
	airbag := fresh["tracks"].([]any)[0].(map[string]any)["id"].(string)
	owner.do("POST", "/api/v1/items/"+airbag+"/listened", map[string]any{"positionMs": 950}, 200)
	if got := owner.do("GET", "/api/v1/playlists/"+freshID, nil, 200); titles(got) != "Hunter,Lucky" || got["count"] != 2.0 {
		t.Fatalf("after listening: %v", got)
	}
	owner.do("POST", "/api/v1/items/"+airbag+"/favorite", map[string]any{"favorite": true}, 200)
	fav := owner.do("POST", "/api/v1/playlists", map[string]any{"name": "Loved",
		"smart": smart("title", rule("favorite", "is", true))}, 201)
	if titles(fav) != "Airbag" {
		t.Fatalf("favourites: %v", titles(fav))
	}

	// Thumbs on songs: the API takes them, and the "rating" rule follows the owner's.
	lucky := ""
	for _, tr := range owner.do("GET", "/api/v1/playlists/"+id, nil, 200)["tracks"].([]any) {
		if tr.(map[string]any)["title"] == "Lucky" {
			lucky = tr.(map[string]any)["id"].(string)
		}
	}
	owner.do("PUT", "/api/v1/items/"+airbag+"/rating", map[string]any{"rating": 1}, 200)
	owner.do("PUT", "/api/v1/items/"+lucky+"/rating", map[string]any{"rating": -1}, 200)
	owner.do("PUT", "/api/v1/items/"+airbag+"/rating", map[string]any{"rating": 2}, 422)
	if ud := owner.do("GET", "/api/v1/items/"+airbag, nil, 200)["userData"].(map[string]any); ud["rating"] != 1.0 {
		t.Fatalf("song userData rating: %v", ud)
	}
	ratingList := func(op, v string) string {
		pl := owner.do("POST", "/api/v1/playlists", map[string]any{"name": "R " + op + v,
			"smart": smart("title", rule("rating", op, v))}, 201)
		defer owner.do("DELETE", "/api/v1/playlists/"+pl["id"].(string), nil, 204)
		return titles(pl)
	}
	if got := ratingList("is", "up"); got != "Airbag" {
		t.Fatalf("thumbs up: %v", got)
	}
	if got := ratingList("is", "down"); got != "Lucky" {
		t.Fatalf("thumbs down: %v", got)
	}
	if got := ratingList("is", "none"); got != "Hunter" {
		t.Fatalf("not rated: %v", got)
	}
	if got := ratingList("is_not", "down"); got != "Airbag,Hunter" {
		t.Fatalf("not thumbs down: %v", got)
	}
	owner.do("PUT", "/api/v1/items/"+airbag+"/rating", map[string]any{"rating": 0}, 200)

	// Listed, played like other playlists, a source for other playlists.
	list := decodeList(t, owner, "/api/v1/playlists")
	counts := map[string]any{}
	for _, p := range list {
		counts[p["name"].(string)] = p["count"]
		if p["name"] == "Rock" && p["smart"] == nil {
			t.Fatalf("listed: %v", p)
		}
	}
	if counts["Rock"] != 2.0 || counts["Unplayed"] != 2.0 || counts["Loved"] != 1.0 {
		t.Fatalf("list counts: %v", counts)
	}
	if tr := decodeList(t, owner, "/api/v1/items/"+id+"/tracks"); len(tr) != 2 || tr[0]["fileId"] == nil {
		t.Fatalf("tracks to play: %v", tr)
	}
	manual := owner.do("POST", "/api/v1/playlists", map[string]any{"name": "Copy", "itemIds": []string{id}}, 201)
	if titles(manual) != "Airbag,Lucky" || manual["smart"] != nil {
		t.Fatalf("a smart playlist as a source: %v", manual)
	}

	// Songs cannot be changed by hand; rules and name can.
	owner.do("POST", "/api/v1/playlists/"+id+"/entries", map[string]any{"itemIds": []string{airbag}}, 409)
	owner.do("DELETE", "/api/v1/playlists/"+id+"/entries/"+airbag, nil, 409)
	owner.do("PUT", "/api/v1/playlists/"+id+"/order", map[string]any{"entryIds": []string{}}, 409)
	owner.do("PATCH", "/api/v1/playlists/"+id, map[string]any{}, 422)
	owner.do("PATCH", "/api/v1/playlists/"+id, map[string]any{"smart": smart("title", rule("nope", "is", "x"))}, 422)
	if got := owner.do("PATCH", "/api/v1/playlists/"+id, map[string]any{"name": "Rocks"}, 200); got["name"] != "Rocks" || titles(got) != "Airbag,Lucky" {
		t.Fatalf("rename: %v", got)
	}
	edit := smart("title", rule("genre", "is", "electronic"))
	edit["limit"] = map[string]any{"count": 5}
	if got := owner.do("PATCH", "/api/v1/playlists/"+id, map[string]any{"smart": edit}, 200); got["name"] != "Rocks" || titles(got) != "Hunter" {
		t.Fatalf("edit rules: %v", got)
	}
	owner.do("PATCH", "/api/v1/playlists/"+manual["id"].(string), map[string]any{"smart": edit}, 409)

	// Preview: what rules pick now, nothing saved.
	pv := owner.do("POST", "/api/v1/playlists/preview", smart("year", map[string]any{"field": "year", "op": "between", "value": 1990, "value2": 2000}), 200)
	if pv["count"] != 3.0 || len(pv["tracks"].([]any)) != 3 {
		t.Fatalf("preview: %v", pv)
	}
	owner.do("POST", "/api/v1/playlists/preview", smart("title", rule("genre", "is", 5)), 422)
	owner.do("POST", "/api/v1/playlists/preview", map[string]any{"rules": []any{}, "limit": "x"}, 400)
	rnd := owner.do("POST", "/api/v1/playlists/preview", smart("random"), 200)
	if rnd["count"] != 3.0 {
		t.Fatalf("random preview: %v", rnd)
	}

	// Songs from smart playlists: each at most once, and only a few at a time.
	var smartIDs []string
	for _, n := range []string{"S1", "S2", "S3", "S4"} {
		smartIDs = append(smartIDs, owner.do("POST", "/api/v1/playlists", map[string]any{"name": n, "smart": smart("title")}, 201)["id"].(string))
	}
	owner.do("POST", "/api/v1/playlists", map[string]any{"name": "Four", "itemIds": smartIDs}, 422)
	rep := []string{}
	for i := 0; i < 500; i++ {
		rep = append(rep, smartIDs[0])
	}
	if got := owner.do("POST", "/api/v1/playlists", map[string]any{"name": "Once", "itemIds": rep}, 201); got["count"] != 3.0 {
		t.Fatalf("a repeated smart playlist counted once: %v", got)
	}

	// Rules that no longer pass (a newer field after a downgrade, a damaged backup)
	// leave a playlist with no songs, still listed and still editable.
	broken := owner.do("POST", "/api/v1/playlists", map[string]any{"name": "Broken", "smart": smart("title")}, 201)["id"].(string)
	garbage := owner.do("POST", "/api/v1/playlists", map[string]any{"name": "Garbage", "smart": smart("title")}, 201)["id"].(string)
	raw, err := sql.Open("sqlite", "file:"+filepath.Join(dataDir, "muncher.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	for id, rules := range map[string]string{
		broken:  `{"kind":"song","match":"all","rules":[{"field":"future_field","op":"is","value":"x"}],"sort":"title","desc":false,"limit":{}}`,
		garbage: `{not json`,
	} {
		if _, err := raw.Exec(`UPDATE playlists SET rules = ? WHERE id = ?`, rules, id); err != nil {
			t.Fatal(err)
		}
	}
	raw.Close()
	for _, bid := range []string{broken, garbage} {
		got := owner.do("GET", "/api/v1/playlists/"+bid, nil, 200)
		if got["invalidRules"] != true || got["count"] != 0.0 || got["smart"] == nil || len(got["tracks"].([]any)) != 0 {
			t.Fatalf("invalid rules: %v", got)
		}
		owner.do("POST", "/api/v1/playlists/"+bid+"/entries", map[string]any{"itemIds": []string{airbag}}, 409)
	}
	invalid := 0
	for _, p := range decodeList(t, owner, "/api/v1/playlists") {
		if p["invalidRules"] == true {
			invalid++
		}
	}
	if invalid != 2 {
		t.Fatalf("listed invalid playlists: %d", invalid)
	}
	if got := owner.do("PATCH", "/api/v1/playlists/"+broken, map[string]any{"smart": smart("title", rule("genre", "is", "rock"))}, 200); got["invalidRules"] != nil || got["count"] != 2.0 {
		t.Fatalf("repaired: %v", got)
	}

	// Previews are rate limited per person.
	limited := false
	for i := 0; i < 45 && !limited; i++ {
		b, _ := json.Marshal(smart("title"))
		req, _ := http.NewRequest("POST", owner.base+"/api/v1/playlists/preview", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		resp, err := owner.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		limited = resp.StatusCode == http.StatusTooManyRequests
	}
	if !limited {
		t.Fatal("previews were never limited")
	}

	// Someone with no library access sees nothing of it, and cannot open it.
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "bob", "password": "bobs long passphrase",
		"allLibraries": false, "libraryIds": []string{}}, 201)
	bob := signIn(t, owner, "bob", "bobs long passphrase")
	bob.do("GET", "/api/v1/playlists/"+id, nil, 404)
	bob.do("PATCH", "/api/v1/playlists/"+id, map[string]any{"name": "x"}, 404)
	bob.do("DELETE", "/api/v1/playlists/"+id, nil, 404)
	bob.do("GET", "/api/v1/items/"+id+"/tracks", nil, 404)
	bp := bob.do("POST", "/api/v1/playlists", map[string]any{"name": "Mine", "smart": smart("title")}, 201)
	if bp["count"] != 0.0 {
		t.Fatalf("a person without access picked songs: %v", bp)
	}
	if bpv := bob.do("POST", "/api/v1/playlists/preview", smart("title"), 200); bpv["count"] != 0.0 {
		t.Fatalf("preview without access: %v", bpv)
	}
	if got := bob.do("POST", "/api/v1/playlists", map[string]any{"name": "Copy", "itemIds": []string{id}}, 201); titles(got) != "" {
		t.Fatalf("copied someone else's playlist: %v", got)
	}

	// The Jellyfin-compatible API shows it, plays it, and keeps it read-only.
	app := &jfClient{t: t, base: base, app: "Finamp", device: "Phone", deviceID: "finamp-1"}
	auth := app.ownerSignIn(owner)
	app.token = auth["AccessToken"].(string)
	uid := auth["User"].(map[string]any)["Id"].(string)
	lists := byName(app.list("/Items?IncludeItemTypes=Playlist&Recursive=true"))
	if lists["Rocks"]["Type"] != "Playlist" || lists["Rocks"]["ChildCount"] != 1.0 || lists["Unplayed"]["ChildCount"] != 2.0 {
		t.Fatalf("playlists: %v", lists)
	}
	jid := lists["Rocks"]["Id"].(string)
	entries := app.list("/Playlists/" + jid + "/Items?UserId=" + uid)
	if len(entries) != 1 || entries[0].(map[string]any)["Name"] != "Hunter" || entries[0].(map[string]any)["Type"] != "Audio" {
		t.Fatalf("entries: %v", entries)
	}
	if v := app.list("/Items?ParentId=" + jid); len(v) != 1 {
		t.Fatalf("items of the playlist: %v", v)
	}
	info := app.do("GET", "/Playlists/"+jid, nil, 200)
	if ids, _ := info["ItemIds"].([]any); len(ids) != 1 {
		t.Fatalf("playlist info: %v", info)
	}
	songID := entries[0].(map[string]any)["Id"].(string)
	app.do("POST", "/Playlists/"+jid+"/Items?Ids="+songID, nil, 403)
	app.do("DELETE", "/Playlists/"+jid+"/Items?EntryIds="+songID, nil, 403)
	app.do("POST", "/Playlists/"+jid+"/Items/"+songID+"/Move/0", nil, 403)
	if still := app.list("/Playlists/" + jid + "/Items"); len(still) != 1 {
		t.Fatalf("changed by an app: %v", still)
	}
	// A manual playlist still takes songs from an app.
	made := app.do("POST", "/Playlists?Name=Mine&Ids="+songID+"&UserId="+uid, map[string]any{}, 200)
	if e := app.list("/Playlists/" + made["Id"].(string) + "/Items"); len(e) != 1 {
		t.Fatalf("manual playlist: %v", e)
	}
	app.do("DELETE", "/Items/"+jid, nil, 204)
	owner.do("GET", "/api/v1/playlists/"+id, nil, 404)
}
