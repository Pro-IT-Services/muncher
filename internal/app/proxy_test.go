package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Behind a trusted reverse proxy that serves HTTPS, signing in works (the
// cross-site check sees the visitor's https origin), the cookie is Secure,
// and sign-in limits count each visitor, not the proxy.
func TestTrustedProxy(t *testing.T) {
	t.Setenv("MUNCHER_TRUSTED_PROXIES", "loopback")
	c, _, stop := setUp(t)
	defer stop()

	login := func(password, visitor string, proxied bool) *http.Response {
		t.Helper()
		code := ""
		if password == "a good long phrase" && proxied {
			code = c.recoveryCode()
		}
		b, _ := json.Marshal(map[string]any{"username": "owner", "password": password, "code": code, "useCookie": true})
		req, _ := http.NewRequest("POST", c.base+"/api/v1/auth/login", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://media.example.com")
		if proxied {
			req.Header.Set("X-Forwarded-For", visitor)
			req.Header.Set("X-Forwarded-Proto", "https")
			req.Header.Set("X-Forwarded-Host", "media.example.com")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}

	// Without the proxy's headers the https page is another site.
	if r := login("a good long phrase", "", false); r.StatusCode != 403 {
		t.Fatalf("not proxied: %d", r.StatusCode)
	}
	r := login("a good long phrase", "198.51.100.7", true)
	if r.StatusCode != 200 {
		t.Fatalf("proxied sign-in: %d", r.StatusCode)
	}
	cookie := r.Header.Get("Set-Cookie")
	if !strings.Contains(cookie, "Secure") {
		t.Fatalf("cookie not Secure: %s", cookie)
	}

	// One visitor guessing does not lock the account for another.
	for i := 0; i < 5; i++ {
		if r := login("wrong guess", "198.51.100.8", true); r.StatusCode != 401 {
			t.Fatalf("wrong password %d: %d", i, r.StatusCode)
		}
	}
	if r := login("wrong guess", "198.51.100.8", true); r.StatusCode != 429 {
		t.Fatalf("guesser not limited: %d", r.StatusCode)
	}
	if r := login("a good long phrase", "198.51.100.9", true); r.StatusCode != 200 {
		t.Fatalf("another visitor: %d", r.StatusCode)
	}
}
