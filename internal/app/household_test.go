package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"muncher/internal/testmedia"
)

// signIn returns a client for another person, with its own cookies. The
// owner (who has two-factor sign-in) signs in with a recovery code.
func signIn(t *testing.T, owner *client, username, password string) *client {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &client{t: t, base: owner.base, http: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
	code := ""
	if username == "owner" {
		code = owner.recoveryCode()
	}
	c.do("POST", "/api/v1/auth/login", map[string]any{"username": username, "password": password, "code": code, "useCookie": true}, 200)
	return c
}

// withToken calls the API the way a TV app does: a bearer token, no cookies.
func withToken(t *testing.T, base, token, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, base+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func movie(t *testing.T, root, name, rating string, real bool) {
	t.Helper()
	dir := filepath.Join(root, name)
	os.MkdirAll(dir, 0o755)
	if real {
		testmedia.Make(t, filepath.Join(dir, name+".mp4"), testmedia.Options{Seconds: 2, Audio: true})
	} else {
		os.WriteFile(filepath.Join(dir, name+".mkv"), []byte("not really a video "+name), 0o644)
	}
	if rating != "" {
		title := strings.TrimSpace(strings.Split(name, "(")[0])
		os.WriteFile(filepath.Join(dir, name+".nfo"), []byte("<movie><title>"+title+"</title><mpaa>"+rating+"</mpaa></movie>"), 0o644)
	}
}

func titlesOf(t *testing.T, c *client, path string) []string {
	t.Helper()
	var page itemPage
	getJSON(t, c, path, &page)
	var out []string
	for _, it := range page.Items {
		out = append(out, it["title"].(string))
	}
	if page.Total != len(out) {
		t.Fatalf("%s: total %d, items %d", path, page.Total, len(out))
	}
	return out
}

func idsByTitle(t *testing.T, c *client, libID string) map[string]string {
	var page itemPage
	getJSON(t, c, "/api/v1/libraries/"+libID+"/items", &page)
	out := map[string]string{}
	for _, it := range page.Items {
		out[it["title"].(string)] = it["id"].(string)
	}
	return out
}

// TestHouseholdScenario is Phase 4's exit criterion: a family shares one
// server, each person sees what they should, a TV signs in with a code,
// history and statistics are per person, and new titles are announced only
// to those allowed to see them.
func TestHouseholdScenario(t *testing.T) {
	testmedia.Require(t)
	t.Setenv("MUNCHER_TMDB_KEY", "")
	owner, _, stop := setUp(t)
	defer stop()

	media := t.TempDir()
	moviesDir, kidsDir := filepath.Join(media, "Movies"), filepath.Join(media, "Kids")
	movie(t, moviesDir, "Dark (2020)", "R", false)
	movie(t, moviesDir, "Family (2021)", "PG", true)
	movie(t, moviesDir, "Mystery (2019)", "", false) // no rating
	movie(t, kidsDir, "Cartoon (2018)", "G", false)
	movies := owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Movies", "kind": "movie", "paths": []string{moviesDir}}, 201)["id"].(string)
	kidsLib := owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Kids", "kind": "movie", "paths": []string{kidsDir}}, 201)["id"].(string)
	waitIdle(t, owner)
	ids := idsByTitle(t, owner, movies)
	if len(ids) != 3 {
		t.Fatalf("owner sees %v", ids)
	}

	// The owner sets up the family.
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "dad", "password": "dads long passphrase"}, 201)
	kid := owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "kid", "password": "kids long passphrase", "role": "child",
		"allLibraries": false, "libraryIds": []string{movies, kidsLib}, "maxAge": 10, "blockUnrated": true}, 201)
	if kid["maxAge"] != float64(10) || kid["maxContentRating"] == "" || len(kid["libraryIds"].([]any)) != 2 {
		t.Fatalf("kid: %v", kid)
	}
	mom := owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "mom", "password": "moms long passphrase", "role": "admin"}, 201)
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "dad", "password": "another long phrase"}, 409)
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "x", "password": "another long phrase", "role": "owner"}, 422)
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "y", "password": "short"}, 422)

	dad := signIn(t, owner, "dad", "dads long passphrase")
	kidc := signIn(t, owner, "kid", "kids long passphrase")
	momc := signIn(t, owner, "mom", "moms long passphrase")
	// An admin needs two-factor sign-in for the admin pages.
	momc.do("GET", "/api/v1/admin/users", nil, 403)
	momc.enable2FA("moms long passphrase")

	// What each person sees.
	if got := titlesOf(t, dad, "/api/v1/libraries/"+movies+"/items"); len(got) != 3 {
		t.Fatalf("dad sees %v", got)
	}
	if got := titlesOf(t, kidc, "/api/v1/libraries/"+movies+"/items"); len(got) != 1 || got[0] != "Family" {
		t.Fatalf("kid sees %v", got)
	}
	var libs []map[string]any
	getJSON(t, kidc, "/api/v1/libraries", &libs)
	if len(libs) != 2 {
		t.Fatalf("kid libraries: %v", libs)
	}
	// Hidden titles do not exist for the kid, however they are reached.
	for _, path := range []string{
		"/api/v1/items/" + ids["Dark"], "/api/v1/items/" + ids["Mystery"], "/api/v1/items/" + ids["Dark"] + "/children",
	} {
		kidc.do("GET", path, nil, 404)
	}
	kidc.do("POST", "/api/v1/items/"+ids["Dark"]+"/playback", map[string]any{"profileName": "chrome"}, 404)
	kidc.do("POST", "/api/v1/items/"+ids["Dark"]+"/progress", map[string]any{"positionMs": 1000, "durationMs": 9000}, 404)
	var dark struct {
		Versions []struct {
			Files []struct {
				ID string `json:"id"`
			} `json:"files"`
		} `json:"versions"`
	}
	getJSON(t, owner, "/api/v1/items/"+ids["Dark"], &dark)
	kidc.do("GET", "/api/v1/files/"+dark.Versions[0].Files[0].ID+"/stream", nil, 404)
	var found struct {
		Items []map[string]any `json:"items"`
	}
	getJSON(t, kidc, "/api/v1/search?q=dark", &found)
	if len(found.Items) != 0 {
		t.Fatalf("kid finds %v", found.Items)
	}
	var home struct {
		RecentlyAdded []map[string]any `json:"recentlyAdded"`
	}
	getJSON(t, kidc, "/api/v1/home", &home)
	if len(home.RecentlyAdded) != 2 { // Family and Cartoon
		t.Fatalf("kid home: %v", home.RecentlyAdded)
	}
	// The kid cannot reach admin pages.
	kidc.do("GET", "/api/v1/admin/users", nil, 403)

	// The kid watches something; history is per person.
	pl := kidc.do("POST", "/api/v1/items/"+ids["Family"]+"/playback", map[string]any{"profileName": "chrome"}, 200)
	kidc.do("POST", "/api/v1/playback/stop", map[string]any{"playId": pl["playId"], "positionMs": 1500}, 204)
	var kidHist, dadHist []map[string]any
	getJSON(t, kidc, "/api/v1/me/history", &kidHist)
	getJSON(t, dad, "/api/v1/me/history", &dadHist)
	if len(kidHist) != 1 || kidHist[0]["itemTitle"] != "Family" || len(dadHist) != 0 {
		t.Fatalf("history: kid %v, dad %v", kidHist, dadHist)
	}
	stats := owner.do("GET", "/api/v1/admin/stats?days=7", nil, 200)
	users := stats["users"].([]any)
	if stats["plays"] != float64(1) || len(users) != 1 || users[0].(map[string]any)["name"] != "kid" {
		t.Fatalf("stats: %v", stats)
	}

	// A TV signs in with a code that dad approves on his phone.
	code, start := withToken(t, owner.base, "", "POST", "/api/v1/auth/device/start",
		map[string]any{"device": map[string]any{"id": "tv-living-room", "name": "Living room TV", "client": "Muncher TV", "platform": "android-tv"}})
	if code != 200 || len(start["userCode"].(string)) != 9 {
		t.Fatalf("start: %d %v", code, start)
	}
	look := dad.do("POST", "/api/v1/auth/device/decide", map[string]any{"userCode": strings.ToLower(start["userCode"].(string))}, 200)
	if look["device"].(map[string]any)["name"] != "Living room TV" {
		t.Fatalf("lookup: %v", look)
	}
	dad.do("POST", "/api/v1/auth/device/decide", map[string]any{"userCode": "ZZZZ-ZZZZ"}, 404)
	dad.do("POST", "/api/v1/auth/device/decide", map[string]any{"userCode": start["userCode"], "approve": true}, 200)
	code, tok := withToken(t, owner.base, "", "POST", "/api/v1/auth/device/poll", map[string]any{"deviceCode": start["deviceCode"]})
	if code != 200 || tok["token"] == nil {
		t.Fatalf("poll: %d %v", code, tok)
	}
	tvToken := tok["token"].(string)
	if code, me := withToken(t, owner.base, tvToken, "GET", "/api/v1/auth/me", nil); code != 200 || me["username"] != "dad" {
		t.Fatalf("tv is %v", me)
	}
	if code, _ := withToken(t, owner.base, "", "POST", "/api/v1/auth/device/poll", map[string]any{"deviceCode": start["deviceCode"]}); code != 400 {
		t.Fatalf("code used twice: %d", code)
	}
	// Dad sees the TV among his devices and signs it out.
	var devices []map[string]any
	getJSON(t, dad, "/api/v1/me/devices", &devices)
	var tvID string
	for _, d := range devices {
		if d["name"] == "Living room TV" {
			tvID = d["id"].(string)
		}
	}
	if tvID == "" {
		t.Fatalf("devices: %v", devices)
	}
	dad.do("DELETE", "/api/v1/me/devices/"+tvID, nil, 204)
	if code, _ := withToken(t, owner.base, tvToken, "GET", "/api/v1/auth/me", nil); code != 401 {
		t.Fatalf("signed-out TV: %d", code)
	}

	// New titles are announced to those who may see them.
	movie(t, moviesDir, "Horror (2022)", "R", false)
	movie(t, kidsDir, "Toons (2022)", "G", false)
	owner.do("POST", "/api/v1/admin/libraries/"+movies+"/scan", nil, 202)
	owner.do("POST", "/api/v1/admin/libraries/"+kidsLib+"/scan", nil, 202)
	waitIdle(t, owner)
	notes := func(c *client) string {
		var n struct {
			Unread float64          `json:"unread"`
			Items  []map[string]any `json:"items"`
		}
		getJSON(t, c, "/api/v1/me/notifications", &n)
		var parts []string
		for _, it := range n.Items {
			parts = append(parts, it["title"].(string))
		}
		return strings.Join(parts, " | ")
	}
	if k := notes(kidc); !strings.Contains(k, "Toons") || strings.Contains(k, "Horror") {
		var n map[string]any
		getJSON(t, kidc, "/api/v1/me/notifications", &n)
		var jl []map[string]any
		getJSON(t, owner, "/api/v1/admin/jobs?limit=20", &jl)
		for _, j := range jl {
			t.Logf("job %v %v %v", j["kind"], j["state"], j["createdAt"])
		}
		t.Fatalf("kid notifications: %s %v", k, n)
	}
	if d := notes(dad); !strings.Contains(d, "Toons") || !strings.Contains(d, "Horror") {
		t.Fatalf("dad notifications: %s", d)
	}
	kidc.do("POST", "/api/v1/me/notifications/read", nil, 204)
	if n := kidc.do("GET", "/api/v1/me/notifications", nil, 200); n["unread"] != float64(0) {
		t.Fatalf("unread after reading: %v", n["unread"])
	}

	// Roles: an admin manages people, but not the owner or other admins'
	// roles; nobody changes their own role or locks themselves out.
	momID := mom["id"].(string)
	var all struct {
		Users []map[string]any `json:"users"`
	}
	getJSON(t, owner, "/api/v1/admin/users", &all)
	uid := map[string]string{}
	for _, u := range all.Users {
		uid[u["username"].(string)] = u["id"].(string)
	}
	momc.do("PATCH", "/api/v1/admin/users/"+uid["owner"], map[string]any{"disabled": true}, 403)
	// Nor see or sign out the owner's devices.
	momc.do("GET", "/api/v1/admin/users/"+uid["owner"]+"/devices", nil, 403)
	var ownerDevs []map[string]any
	getJSON(t, owner, "/api/v1/me/devices", &ownerDevs)
	momc.do("DELETE", "/api/v1/admin/users/"+uid["owner"]+"/devices/"+ownerDevs[0]["id"].(string), nil, 403)
	owner.do("GET", "/api/v1/auth/me", nil, 200)
	momc.do("GET", "/api/v1/admin/users/"+uid["kid"]+"/devices", nil, 200)
	momc.do("PATCH", "/api/v1/admin/users/"+uid["dad"], map[string]any{"role": "admin"}, 403)
	momc.do("PATCH", "/api/v1/admin/users/"+momID, map[string]any{"role": "user"}, 403)
	// Nobody sets their own password without knowing the current one.
	momc.do("PATCH", "/api/v1/admin/users/"+momID, map[string]any{"password": "taken over account"}, 403)
	owner.do("PATCH", "/api/v1/admin/users/"+uid["owner"], map[string]any{"password": "taken over account"}, 403)
	// A display-name change does not write back limits loaded earlier.
	kidc.do("PATCH", "/api/v1/me", map[string]any{"displayName": "Kiddo"}, 200)
	momc.do("DELETE", "/api/v1/admin/users/"+momID, nil, 403)
	owner.do("DELETE", "/api/v1/admin/users/"+uid["owner"], nil, 403)
	momc.do("PATCH", "/api/v1/admin/users/"+uid["kid"], map[string]any{"maxAge": 17}, 200)
	if got := titlesOf(t, kidc, "/api/v1/libraries/"+movies+"/items"); len(got) != 3 { // Family, Dark, Horror; Mystery still unrated
		t.Fatalf("kid after raising the limit: %v", got)
	}
	momc.do("PATCH", "/api/v1/admin/users/"+uid["kid"], map[string]any{"maxAge": nil, "blockUnrated": false}, 200)
	if got := titlesOf(t, kidc, "/api/v1/libraries/"+movies+"/items"); len(got) != 4 {
		t.Fatalf("kid without a limit: %v", got)
	}

	// Disabling dad signs him out everywhere at once.
	owner.do("PATCH", "/api/v1/admin/users/"+uid["dad"], map[string]any{"disabled": true}, 200)
	dad.do("GET", "/api/v1/auth/me", nil, 401)
	kidc.do("GET", "/api/v1/auth/me", nil, 200)
	jar, _ := cookiejar.New(nil)
	again := &client{t: t, base: owner.base, http: &http.Client{Jar: jar}}
	again.do("POST", "/api/v1/auth/login", map[string]any{"username": "dad", "password": "dads long passphrase", "useCookie": true}, 403)

	// Preferences and password, by the person themselves.
	kidc.do("PUT", "/api/v1/me/prefs", map[string]any{"audioLanguage": "SK", "subtitleLanguage": "sk", "subtitleMode": "always"}, 200)
	if p := kidc.do("GET", "/api/v1/me/prefs", nil, 200); p["audioLanguage"] != "sk" || p["subtitleMode"] != "always" {
		t.Fatalf("prefs: %v", p)
	}
	kidc.do("POST", "/api/v1/me/password", map[string]any{"currentPassword": "wrong one entirely", "newPassword": "a new long passphrase"}, 422)
	kidc.do("POST", "/api/v1/me/password", map[string]any{"currentPassword": "kids long passphrase", "newPassword": "a new long passphrase"}, 204)
	kidc.do("GET", "/api/v1/auth/me", nil, 200) // this device stays signed in
	signIn(t, owner, "kid", "a new long passphrase")

	// A token client signing out inside a browser does not sign the browser out.
	code, login := withToken(t, owner.base, "", "POST", "/api/v1/auth/login",
		map[string]any{"username": "kid", "password": "a new long passphrase", "device": map[string]any{"id": "script"}})
	if code != 200 {
		t.Fatalf("token login: %d", code)
	}
	req, _ := http.NewRequest("POST", owner.base+"/api/v1/auth/logout", nil)
	req.Header.Set("Authorization", "Bearer "+login["token"].(string))
	resp, err := owner.http.Do(req) // carries the owner's cookie too
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	owner.do("GET", "/api/v1/auth/me", nil, 200)

	// Backups run daily.
	var tasks []map[string]any
	getJSON(t, owner, "/api/v1/admin/tasks", &tasks)
	daily := false
	for _, tk := range tasks {
		daily = daily || (tk["key"] == TaskBackup && tk["enabled"] == true)
	}
	if !daily {
		t.Fatal("no daily backup")
	}
}
