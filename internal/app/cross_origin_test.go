package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"muncher/internal/api"
)

// TestCrossOriginApps: a TV app that is a web page from another origin (the Samsung app runs
// from its own package) can sign in with a code or a password and use the API with its
// bearer token; a browser session (cookie) still cannot be used from another origin, and
// setup is never reachable from one.
func TestCrossOriginApps(t *testing.T) {
	owner, _, stop := setUp(t)
	defer stop()

	send := func(method, path, origin, bearer string, body any) (*http.Response, map[string]any) {
		t.Helper()
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, owner.base+path, rd)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := http.DefaultClient.Do(req) // no cookies
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out := map[string]any{}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp, out
	}
	const app = "file://" // what a packaged TV app sends

	// A preflight is answered for any origin, without credentials.
	req, _ := http.NewRequest("OPTIONS", owner.base+"/api/v1/home", nil)
	req.Header.Set("Origin", app)
	req.Header.Set("Access-Control-Request-Method", "GET")
	req.Header.Set("Access-Control-Request-Headers", "authorization")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 204 || resp.Header.Get("Access-Control-Allow-Origin") != "*" ||
		resp.Header.Get("Access-Control-Allow-Credentials") != "" || resp.Header.Get("Access-Control-Allow-Headers") == "" {
		t.Fatalf("preflight: %d %v", resp.StatusCode, resp.Header)
	}

	// Device-code sign-in from the app, approved by the owner's browser session.
	device := map[string]any{"id": "tv-1", "name": "Samsung TV", "client": "Muncher for Samsung TV", "platform": "tizen"}
	resp, code := send("POST", "/api/v1/auth/device/start", app, "", map[string]any{"device": device})
	if resp.StatusCode != 200 || resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("device start: %d %v", resp.StatusCode, code)
	}
	owner.do("POST", "/api/v1/auth/device/decide", map[string]any{"userCode": code["userCode"], "approve": true}, 200)
	resp, signed := send("POST", "/api/v1/auth/device/poll", app, "", map[string]any{"deviceCode": code["deviceCode"]})
	token, _ := signed["token"].(string)
	if resp.StatusCode != 200 || token == "" {
		t.Fatalf("device poll: %d %v", resp.StatusCode, signed)
	}

	// The token works for reading and writing from the app's origin.
	if resp, _ := send("GET", "/api/v1/home", app, token, nil); resp.StatusCode != 200 || resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("home from the app: %d %v", resp.StatusCode, resp.Header)
	}
	if resp, body := send("PUT", "/api/v1/me/prefs", app, token, map[string]any{"subtitleMode": "always"}); resp.StatusCode != 200 {
		t.Fatalf("prefs from the app: %d %v", resp.StatusCode, body)
	}

	// Password sign-in from another origin gets a token, never a cookie.
	creds := map[string]any{"username": "owner", "password": "a good long phrase", "code": owner.recoveryCode(), "device": device}
	if resp, body := send("POST", "/api/v1/auth/login", app, "", creds); resp.StatusCode != 200 || body["token"] == nil || len(resp.Cookies()) != 0 {
		t.Fatalf("login from the app: %d %v %v", resp.StatusCode, body, resp.Cookies())
	}
	creds["useCookie"] = true
	if resp, _ := send("POST", "/api/v1/auth/login", "https://evil.example", "", creds); resp.StatusCode != 403 || len(resp.Cookies()) != 0 {
		t.Fatalf("cookie login from another site: %d %v", resp.StatusCode, resp.Cookies())
	}

	// A website is not an app: it gets no CORS answer, cannot start or poll a device code
	// or sign in, and a token does not help it either.
	const site = "https://evil.example"
	if resp, _ := send("GET", "/api/v1/system/info", site, "", nil); resp.Header.Get("Access-Control-Allow-Origin") != "" || resp.Header.Get("Vary") == "" {
		t.Fatalf("read from a website: %v", resp.Header)
	}
	if resp, _ := send("POST", "/api/v1/auth/device/start", site, "", map[string]any{"device": device}); resp.StatusCode != 403 {
		t.Fatalf("device start from a website: %d", resp.StatusCode)
	}
	if resp, _ := send("POST", "/api/v1/auth/login", site, "", creds); resp.StatusCode != 403 {
		t.Fatalf("login from a website: %d", resp.StatusCode)
	}
	if resp, _ := send("PUT", "/api/v1/me/prefs", site, token, map[string]any{"subtitleMode": "off"}); resp.StatusCode != 403 {
		t.Fatalf("write with a token from a website: %d", resp.StatusCode)
	}
	// An origin the admin lists (MUNCHER_APP_ORIGINS) is an app.
	api.SetAppOrigins([]string{"https://tv.example.com, https://other.example"})
	defer api.SetAppOrigins(nil)
	if resp, _ := send("GET", "/api/v1/home", "https://tv.example.com", token, nil); resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("listed origin: %v", resp.Header)
	}

	// Without a bearer token, writes from another origin stay refused, and setup is never
	// reachable from one, made-up token or not.
	if resp, _ := send("PUT", "/api/v1/me/prefs", "https://evil.example", "", map[string]any{"subtitleMode": "off"}); resp.StatusCode != 403 {
		t.Fatalf("write without a token from another site: %d", resp.StatusCode)
	}
	if resp, _ := send("POST", "/api/v1/setup/complete", "https://evil.example", "made-up", map[string]any{}); resp.StatusCode != 403 && resp.StatusCode != 404 {
		t.Fatalf("setup from another site: %d", resp.StatusCode)
	}
	// The owner's own browser session is unaffected.
	if p := owner.do("GET", "/api/v1/me/prefs", nil, 200); p["subtitleMode"] != "always" {
		t.Fatalf("prefs: %v", p)
	}
}
