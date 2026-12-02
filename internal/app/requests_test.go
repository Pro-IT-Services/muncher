package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"muncher/internal/metadata/tmdbfake"
	"muncher/internal/requests/fulfil/arrfake"
)

// waitRequest waits until a request reaches a status.
func waitRequest(t *testing.T, c *client, id, want string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	var r map[string]any
	for time.Now().Before(deadline) {
		r = c.do("GET", "/api/v1/requests/"+id, nil, 200)
		if r["status"] == want {
			return r
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("request %s is %v, want %s: %v", id, r["status"], want, r)
	return nil
}

func notifications(t *testing.T, c *client) []string {
	t.Helper()
	var out []string
	for _, n := range c.do("GET", "/api/v1/me/notifications", nil, 200)["items"].([]any) {
		out = append(out, n.(map[string]any)["title"].(string))
	}
	return out
}

func hasPrefix(list []string, prefix string) bool {
	for _, s := range list {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

func arrHook(t *testing.T, base, password string, body any) int {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", base+"/api/v1/hooks/arr", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth("muncher", password)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// TestRequestsAPI walks the whole loop against stand-ins for TMDb, OMDb,
// fanart.tv, Radarr and Sonarr: discover, request, quota, approve, send,
// download progress, import webhook, scan, available, notifications; then
// issues.
func TestRequestsAPI(t *testing.T) {
	fake := &tmdbfake.Server{Key: "good-key"}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	fake.ImageBase = srv.URL + "/img"
	t.Setenv("MUNCHER_TMDB_URL", srv.URL+"/3")
	t.Setenv("MUNCHER_TMDB_IMAGE_URL", srv.URL+"/img")
	t.Setenv("MUNCHER_OMDB_URL", srv.URL+"/omdb")
	t.Setenv("MUNCHER_FANART_URL", srv.URL+"/fanart/v3")
	for _, k := range []string{"MUNCHER_TMDB_KEY", "MUNCHER_OMDB_KEY", "MUNCHER_FANART_KEY"} {
		t.Setenv(k, "")
	}
	radarrFake, sonarrFake := arrfake.New("radarr", "rk"), arrfake.New("sonarr", "sk")
	radarr, sonarr := httptest.NewServer(radarrFake), httptest.NewServer(sonarrFake)
	defer radarr.Close()
	defer sonarr.Close()

	owner, _, stop := setUp(t)
	defer stop()
	owner.do("PUT", "/api/v1/admin/settings/metadata", map[string]any{"language": "en-US", "country": "US",
		"tmdbKey": "good-key", "omdbKey": "bad", "fanartKey": "good-key"}, 422)
	st := owner.do("PUT", "/api/v1/admin/settings/metadata", map[string]any{"language": "en-US", "country": "US",
		"tmdbKey": "good-key", "omdbKey": "good-key", "fanartKey": "good-key"}, 200)
	if st["hasOmdbKey"] != true || st["hasFanartKey"] != true {
		t.Fatalf("metadata settings: %v", st)
	}

	media := t.TempDir()
	movies, shows := filepath.Join(media, "Movies"), filepath.Join(media, "TV")
	put := func(rel string) {
		p := filepath.Join(media, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("not really a video "+rel), 0o644)
	}
	put("Movies/Alien (1979)/Alien (1979).mkv")
	for _, e := range []string{"01", "02", "03"} {
		put("TV/Lost/Season 01/Lost - S01E" + e + ".mkv")
	}
	movieLib := owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Movies", "kind": "movie", "paths": []string{movies}}, 201)["id"].(string)
	owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "TV", "kind": "show", "paths": []string{shows}}, 201)
	waitIdle(t, owner)
	alienID := idsByTitle(t, owner, movieLib)["Alien"]

	// OMDb scores and fanart.tv artwork arrived with the metadata.
	alien := owner.do("GET", "/api/v1/items/"+alienID, nil, 200)
	ratings := map[string]float64{}
	for _, r := range alien["ratings"].([]any) {
		ratings[r.(map[string]any)["source"].(string)] = r.(map[string]any)["value"].(float64)
	}
	if ratings["imdb"] != 8.5 || ratings["rotten_tomatoes"] != 98 || ratings["metacritic"] != 89 {
		t.Fatalf("ratings: %v", alien["ratings"])
	}
	var imgs []map[string]any
	getJSON(t, owner, "/api/v1/admin/items/"+alienID+"/images", &imgs)
	kinds := map[string]bool{}
	for _, im := range imgs {
		kinds[im["kind"].(string)+"/"+im["provider"].(string)] = true
	}
	if !kinds["banner/fanart"] || !kinds["thumb/fanart"] || !kinds["logo/fanart"] || !kinds["poster/tmdb"] {
		t.Fatalf("images: %v", kinds)
	}

	// People.
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "alice", "password": "alices long passphrase"}, 201)
	kidID := owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "kid", "password": "kids long passphrase", "role": "child"}, 201)["id"].(string)
	alice := signIn(t, owner, "alice", "alices long passphrase")
	kid := signIn(t, owner, "kid", "kids long passphrase")
	aliceID := alice.do("GET", "/api/v1/auth/me", nil, 200)["id"].(string)

	// Discover: TMDb lists marked with what the server has.
	kid.do("GET", "/api/v1/discover/trending", nil, 403) // children may not request by default
	alice.do("GET", "/api/v1/discover/nope", nil, 404)
	page := alice.do("GET", "/api/v1/discover/trending", nil, 200)
	marks := map[string]map[string]any{}
	for _, r := range page["results"].([]any) {
		m := r.(map[string]any)
		marks[m["title"].(string)] = m
	}
	if marks["Alien"]["library"] != "available" || marks["Alien"]["itemId"] != alienID || marks["Interstellar"]["library"] != nil ||
		marks["Lost"]["library"] != "available" || marks["Interstellar"]["mediaType"] != "movie" || marks["Lost"]["mediaType"] != "show" {
		t.Fatalf("marks: %v %v %v", marks["Alien"], marks["Interstellar"], marks["Lost"])
	}
	if s := alice.do("GET", "/api/v1/discover/movies?q=interstel", nil, 200)["results"].([]any); len(s) != 1 {
		t.Fatalf("search: %v", s)
	}
	lost := alice.do("GET", "/api/v1/discover/show/4607", nil, 200)
	seasons := map[float64]map[string]any{}
	for _, s := range lost["seasons"].([]any) {
		seasons[s.(map[string]any)["number"].(float64)] = s.(map[string]any)
	}
	if lost["library"] != "partial" || seasons[1]["status"] != "available" || seasons[1]["here"] != 3.0 || seasons[2]["here"] != 0.0 ||
		len(lost["recommended"].([]any)) == 0 {
		t.Fatalf("lost: %v %v", lost["library"], seasons)
	}

	// Targets: a wrong key is caught by the test; keys are never sent back.
	tin := map[string]any{"kind": "radarr", "name": "Radarr", "baseUrl": radarr.URL, "apiKey": "wrong"}
	owner.do("POST", "/api/v1/admin/request-targets/test", tin, 502)
	tin["apiKey"] = "rk"
	info := owner.do("POST", "/api/v1/admin/request-targets/test", tin, 200)
	if info["version"] != "Radarr 5.2.6" || len(info["qualityProfiles"].([]any)) != 2 {
		t.Fatalf("radarr info: %v", info)
	}
	tin["isDefault"], tin["options"] = true, map[string]any{"qualityProfileId": 4, "rootFolder": "/data/movies"}
	rt := owner.do("POST", "/api/v1/admin/request-targets", tin, 201)
	if rt["hasKey"] != true || rt["apiKey"] != nil {
		t.Fatalf("target: %v", rt)
	}
	owner.do("POST", "/api/v1/admin/request-targets/test", map[string]any{"id": rt["id"], "kind": "radarr", "name": "Radarr", "baseUrl": radarr.URL}, 200)
	// The stored key never goes to another address.
	owner.do("POST", "/api/v1/admin/request-targets/test", map[string]any{"id": rt["id"], "kind": "radarr", "name": "Radarr", "baseUrl": sonarr.URL}, 422)
	owner.do("PUT", "/api/v1/admin/request-targets/"+rt["id"].(string), map[string]any{"kind": "radarr", "name": "Radarr", "baseUrl": sonarr.URL,
		"isDefault": true}, 422)
	owner.do("POST", "/api/v1/admin/request-targets", map[string]any{"kind": "sonarr", "name": "Sonarr", "baseUrl": sonarr.URL,
		"apiKey": "sk", "isDefault": true, "options": map[string]any{"qualityProfileId": 1, "rootFolder": "/data/tv"}}, 201)
	owner.do("POST", "/api/v1/admin/request-targets", map[string]any{"kind": "radarr", "name": "x", "baseUrl": "ftp://nope", "apiKey": "k"}, 422)

	// Quotas and refusals.
	rs := owner.do("GET", "/api/v1/admin/settings/requests", nil, 200)
	hookPass := rs["hook"].(map[string]any)["password"].(string)
	settings := rs["settings"].(map[string]any)
	settings["movieQuota"] = 1
	owner.do("PUT", "/api/v1/admin/settings/requests", settings, 200)
	alice.do("POST", "/api/v1/requests", map[string]any{"mediaType": "movie", "tmdbId": 348}, 409) // Alien is here
	alice.do("POST", "/api/v1/requests", map[string]any{"mediaType": "movie", "tmdbId": 157336, "is4k": true}, 403)
	req := alice.do("POST", "/api/v1/requests", map[string]any{"mediaType": "movie", "tmdbId": 157336, "note": "for movie night"}, 201)
	if req["status"] != "pending" || req["title"] != "Interstellar" || req["imdbId"] != "tt0816692" ||
		!strings.HasSuffix(req["posterUrl"].(string), "/w342/poster-157336.jpg") {
		t.Fatalf("request: %v", req)
	}
	rid := req["id"].(string)
	alice.do("POST", "/api/v1/requests", map[string]any{"mediaType": "movie", "tmdbId": 872585}, 429) // over quota
	owner.do("POST", "/api/v1/requests", map[string]any{"mediaType": "movie", "tmdbId": 157336}, 409) // requested already
	if lim := alice.do("GET", "/api/v1/me/request-limits", nil, 200); lim["moviesUsed"] != 1.0 || lim["movieQuota"] != 1.0 {
		t.Fatalf("limits: %v", lim)
	}
	if !hasPrefix(notifications(t, owner), "New request: Interstellar (2014)") {
		t.Fatalf("admins not told: %v", notifications(t, owner))
	}
	kid.do("GET", "/api/v1/requests/"+rid, nil, 404) // not theirs
	alice.do("POST", "/api/v1/admin/requests/"+rid+"/approve", map[string]any{}, 403)

	// Approved: sent to Radarr.
	owner.do("POST", "/api/v1/admin/requests/"+rid+"/approve", map[string]any{}, 200)
	waitIdle(t, owner)
	r := waitRequest(t, alice, rid, "processing")
	if p := r["progress"].(map[string]any); p["state"] != "sent" || p["detail"] != "Added to Radarr and searching" || p["error"] != nil {
		t.Fatalf("progress: %v", p)
	}
	if m := radarrFake.Movies[1]; m["tmdbId"] != 157336.0 || m["qualityProfileId"] != 4.0 || m["rootFolderPath"] != "/data/movies" {
		t.Fatalf("radarr got: %v", m)
	}
	if !hasPrefix(notifications(t, alice), "Request approved: Interstellar") {
		t.Fatalf("alice not told: %v", notifications(t, alice))
	}
	owner.do("POST", "/api/v1/admin/requests/"+rid+"/approve", map[string]any{}, 409)

	// Radarr downloads it; the periodic check shows that.
	radarrFake.SetDownloaded(1)
	owner.do("POST", "/api/v1/admin/tasks/requests.check/run", nil, 202)
	waitIdle(t, owner)
	if p := alice.do("GET", "/api/v1/requests/"+rid, nil, 200)["progress"].(map[string]any); p["state"] != "downloaded" {
		t.Fatalf("after download: %v", p)
	}

	// Radarr imports the file and calls the webhook: the library is scanned
	// and the request closes.
	put("Movies/Interstellar (2014)/Interstellar (2014).mkv")
	hook := map[string]any{"eventType": "Download", "movie": map[string]any{"folderPath": filepath.Join(movies, "Interstellar (2014)")},
		"movieFile": map[string]any{"path": filepath.Join(movies, "Interstellar (2014)", "Interstellar (2014).mkv")}}
	if code := arrHook(t, owner.base, "wrong", hook); code != 401 {
		t.Fatalf("hook with a wrong password: %d", code)
	}
	if code := arrHook(t, owner.base, hookPass, map[string]any{"eventType": "Test"}); code != 200 {
		t.Fatalf("test hook: %d", code)
	}
	if code := arrHook(t, owner.base, hookPass, hook); code != 200 {
		t.Fatalf("hook: %d", code)
	}
	waitIdle(t, owner)
	r = waitRequest(t, alice, rid, "available")
	if r["itemId"] == nil || r["itemId"] == "" || r["availableAt"] == nil {
		t.Fatalf("available request: %v", r)
	}
	if !hasPrefix(notifications(t, alice), "Now available: Interstellar (2014)") {
		t.Fatalf("alice not told it arrived: %v", notifications(t, alice))
	}

	// Shows: only seasons not here are asked for.
	show := alice.do("POST", "/api/v1/requests", map[string]any{"mediaType": "show", "tmdbId": 4607}, 201)
	if ss := show["seasons"].([]any); len(ss) != 1 || ss[0].(map[string]any)["number"] != 2.0 || show["tvdbId"] != 73739.0 {
		t.Fatalf("show request: %v", show)
	}
	alice.do("POST", "/api/v1/requests", map[string]any{"mediaType": "show", "tmdbId": 4607, "seasons": []int{2}}, 409)
	alice.do("POST", "/api/v1/requests", map[string]any{"mediaType": "show", "tmdbId": 4607, "seasons": []int{9}}, 422)

	// Alice's own rules: approved without an admin, no movie quota.
	rules := owner.do("PUT", "/api/v1/admin/users/"+aliceID+"/request-rules", map[string]any{"autoApprove": true, "movieQuota": 0}, 200)
	if l := rules["limits"].(map[string]any); l["autoApprove"] != true || l["movieQuota"] != 0.0 || l["overrides"] != true {
		t.Fatalf("rules: %v", rules)
	}
	sev := alice.do("POST", "/api/v1/requests", map[string]any{"mediaType": "show", "tmdbId": 95396, "seasons": []int{1}}, 201)
	waitIdle(t, owner)
	waitRequest(t, alice, sev["id"].(string), "processing")
	owner.do("POST", "/api/v1/admin/requests/"+show["id"].(string)+"/approve", map[string]any{}, 200)
	waitIdle(t, owner)
	waitRequest(t, alice, show["id"].(string), "processing")
	monitored := map[float64]map[float64]bool{}
	for _, s := range sonarrFake.Series {
		m := map[float64]bool{}
		for _, raw := range s["seasons"].([]any) {
			se := raw.(map[string]any)
			m[se["seasonNumber"].(float64)] = se["monitored"].(bool)
		}
		monitored[s["tvdbId"].(float64)] = m
	}
	if !monitored[371980][1] || !monitored[73739][2] || monitored[73739][1] || monitored[73739][3] {
		t.Fatalf("sonarr seasons: %v", monitored)
	}

	// Season 2 of Lost arrives.
	put("TV/Lost/Season 02/Lost - S02E01.mkv")
	if code := arrHook(t, owner.base, hookPass, map[string]any{"eventType": "Download",
		"series": map[string]any{"path": "/elsewhere/Lost"}}); code != 200 { // a path Muncher does not know: every show library
		t.Fatalf("show hook: %d", code)
	}
	waitIdle(t, owner)
	r = waitRequest(t, alice, show["id"].(string), "available")
	if ss := r["seasons"].([]any); ss[0].(map[string]any)["status"] != "available" {
		t.Fatalf("seasons after import: %v", ss)
	}

	// Declining, and withdrawing.
	owner.do("PUT", "/api/v1/admin/users/"+aliceID+"/request-rules", map[string]any{"movieQuota": 0}, 200)
	opp := alice.do("POST", "/api/v1/requests", map[string]any{"mediaType": "movie", "tmdbId": 872585}, 201)
	declined := owner.do("POST", "/api/v1/admin/requests/"+opp["id"].(string)+"/decline", map[string]any{"reason": "Not this one"}, 200)
	if declined["status"] != "declined" || declined["declineReason"] != "Not this one" {
		t.Fatalf("declined: %v", declined)
	}
	if !hasPrefix(notifications(t, alice), "Request declined: Oppenheimer (2023)") {
		t.Fatalf("alice not told of the decline: %v", notifications(t, alice))
	}
	again := alice.do("POST", "/api/v1/requests", map[string]any{"mediaType": "movie", "tmdbId": 872585}, 201)
	kid.do("DELETE", "/api/v1/requests/"+again["id"].(string), nil, 404)
	alice.do("DELETE", "/api/v1/requests/"+again["id"].(string), nil, 204)
	alice.do("DELETE", "/api/v1/requests/"+rid, nil, 409) // not pending any more

	list := alice.do("GET", "/api/v1/requests?status=available", nil, 200)
	if list["total"] != 2.0 {
		t.Fatalf("alice's available requests: %v", list)
	}
	if all := owner.do("GET", "/api/v1/requests", nil, 200); all["total"] != 4.0 {
		t.Fatalf("every request: %v", all["total"])
	}
	owner.do("GET", "/api/v1/requests?status=bogus", nil, 400)

	// Issues.
	is := alice.do("POST", "/api/v1/items/"+alienID+"/issues", map[string]any{"kind": "audio", "body": "No sound after ten minutes"}, 201)
	alice.do("POST", "/api/v1/items/"+alienID+"/issues", map[string]any{"kind": "smell", "body": "?"}, 422)
	iid := is["id"].(string)
	if !hasPrefix(notifications(t, owner), "Problem reported: Alien") {
		t.Fatalf("admins not told of the issue: %v", notifications(t, owner))
	}
	kid.do("GET", "/api/v1/issues/"+iid, nil, 404)
	kid.do("POST", "/api/v1/issues/"+iid+"/comments", map[string]any{"body": "me too"}, 404)
	owner.do("POST", "/api/v1/issues/"+iid+"/comments", map[string]any{"body": "Which audio track?"}, 201)
	if !hasPrefix(notifications(t, alice), "New reply: Alien") {
		t.Fatalf("alice not told of the reply: %v", notifications(t, alice))
	}
	alice.do("POST", "/api/v1/issues/"+iid+"/comments", map[string]any{"body": "The English one"}, 201)
	owner.do("POST", "/api/v1/issues/"+iid+"/resolve", nil, 200)
	got := alice.do("GET", "/api/v1/issues/"+iid, nil, 200)
	if got["status"] != "resolved" || len(got["comments"].([]any)) != 2 || got["commentCount"] != 2.0 {
		t.Fatalf("issue: %v", got)
	}
	if !hasPrefix(notifications(t, alice), "Fixed: Alien") {
		t.Fatalf("alice not told of the fix: %v", notifications(t, alice))
	}
	var issues []map[string]any
	getJSON(t, kid, "/api/v1/issues", &issues)
	if len(issues) != 0 {
		t.Fatalf("kid sees others' issues: %v", issues)
	}
	getJSON(t, owner, "/api/v1/issues?status=resolved", &issues)
	if len(issues) != 1 {
		t.Fatalf("resolved issues: %v", issues)
	}
	owner.do("DELETE", "/api/v1/admin/issues/"+iid, nil, 204)

	// Someone who cannot see the Movies library is not told Alien is there,
	// and may ask for it.
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "bob", "password": "bobs long passphrase",
		"allLibraries": false, "libraryIds": []string{}}, 201)
	bob := signIn(t, owner, "bob", "bobs long passphrase")
	for _, r := range bob.do("GET", "/api/v1/discover/trending", nil, 200)["results"].([]any) {
		if m := r.(map[string]any); m["title"] == "Alien" && (m["library"] != nil || m["itemId"] != nil) {
			t.Fatalf("a hidden title is shown as in the library: %v", m)
		}
	}
	if bobs := bob.do("POST", "/api/v1/requests", map[string]any{"mediaType": "movie", "tmdbId": 348}, 201); bobs["status"] != "pending" {
		t.Fatalf("bob's request: %v", bobs)
	}

	// The kid may be allowed to request after all.
	owner.do("PUT", "/api/v1/admin/users/"+kidID+"/request-rules", map[string]any{"canRequest": true}, 200)
	kid.do("GET", "/api/v1/discover/trending", nil, 200)
}
