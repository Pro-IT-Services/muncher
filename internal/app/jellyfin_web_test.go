package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
)

// The official Jellyfin phone app opens <server>/web/ for its interface: on
// the Jellyfin port it gets Muncher's web interface, on the same address,
// and can sign in and use it there. The Jellyfin API is unchanged beside it.
func TestJellyfinPortServesWebUI(t *testing.T) {
	t.Setenv("MUNCHER_JELLYFIN_LISTEN", "127.0.0.1:0")
	owner, _, stop := setUp(t)
	defer stop()
	st := owner.do("GET", "/api/v1/admin/settings/jellyfin", nil, 200)
	if st["running"] != true {
		t.Fatalf("jellyfin port not running: %v", st)
	}
	base := "http://" + st["address"].(string)

	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(path string) (*http.Response, string) {
		t.Helper()
		resp, err := browser.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	isPage := func(path string) {
		t.Helper()
		resp, body := get(path)
		if resp.StatusCode != 200 || !strings.Contains(body, `<div id="root">`) {
			t.Fatalf("GET %s: %d, not the web interface: %.120s", path, resp.StatusCode, body)
		}
	}

	// What the app opens, then the web interface itself.
	for _, p := range []string{"/web/index.html", "/web/", "/web", "/jellyfin/web/index.html"} {
		if resp, _ := get(p); resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/" {
			t.Fatalf("GET %s: %d to %q", p, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	isPage("/")
	isPage("/item/0123") // a reload on one of its pages
	isPage("/admin/playback")
	if resp, _ := get("/favicon.svg"); resp.StatusCode != 200 {
		t.Fatalf("favicon: %d", resp.StatusCode)
	}
	// The app counts itself connected once the page asks for a file named
	// like Jellyfin's main.*.bundle.js (within 10 s), then loads it again
	// with ?deferred.
	if _, body := get("/"); !strings.Contains(body, `src="/main.muncher.bundle.js"`) {
		t.Fatal("the page does not ask for main.muncher.bundle.js")
	}
	for _, p := range []string{"/main.muncher.bundle.js", "/main.muncher.bundle.js?deferred=true&ts=1"} {
		if resp, _ := get(p); resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Type"), "javascript") {
			t.Fatalf("GET %s: %d %s", p, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
	}

	// Signing in and using Muncher's own API on this address.
	body, _ := json.Marshal(map[string]any{"username": "owner", "password": "a good long phrase", "code": owner.recoveryCode(), "useCookie": true})
	resp, err := browser.Post(base+"/api/v1/auth/login", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("login on the Jellyfin port: %d", resp.StatusCode)
	}
	if resp, body := get("/api/v1/libraries"); resp.StatusCode != 200 || !strings.HasPrefix(body, "[") {
		t.Fatalf("libraries: %d %.80s", resp.StatusCode, body)
	}

	// The Jellyfin API stays as it was: its paths, and a 404 (not a web
	// page) for what it does not know.
	if resp, body := get("/System/Info/Public"); resp.StatusCode != 200 || !strings.Contains(body, `"ProductName":"Jellyfin Server"`) {
		t.Fatalf("public info: %d %.80s", resp.StatusCode, body)
	}
	if resp, body := get("/Users/Me"); resp.StatusCode != 401 || strings.Contains(body, "<html") {
		t.Fatalf("Jellyfin call that needs a token: %d %.80s", resp.StatusCode, body)
	}
	// Capitalised like the web interface's pages, but Jellyfin's: not a page.
	if resp, body := get("/Library/VirtualFolders"); strings.Contains(body, "<html") {
		t.Fatalf("Jellyfin library call got the web interface: %d", resp.StatusCode)
	}
	if resp, body := get("/Some/Unknown/Call"); resp.StatusCode != 404 || strings.Contains(body, "<html") {
		t.Fatalf("unknown Jellyfin call: %d %.80s", resp.StatusCode, body)
	}
}
