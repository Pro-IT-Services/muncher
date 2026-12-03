package app

import "testing"

// The whole watch order on anime pages is off unless the server's default
// or a person's own choice turns it on; the person's choice wins, and null
// goes back to the server's.
func TestWatchOrderListSetting(t *testing.T) {
	c, _, stop := setUp(t)
	defer stop()

	p := c.do("GET", "/api/v1/me/prefs", nil, 200)
	if p["watchOrderList"] != nil || p["serverWatchOrderList"] != false {
		t.Fatalf("defaults: %v", p)
	}
	if f := c.do("GET", "/api/v1/admin/settings/features", nil, 200); f["watchOrderList"] != false {
		t.Fatalf("features: %v", f)
	}

	// The admin shows it to everyone.
	c.do("PUT", "/api/v1/admin/settings/features", map[string]any{"watchOrderList": true}, 200)
	if p = c.do("GET", "/api/v1/me/prefs", nil, 200); p["serverWatchOrderList"] != true || p["watchOrderList"] != nil {
		t.Fatalf("server default on: %v", p)
	}

	// A person hides it for themselves; other preferences keep it.
	base := map[string]any{"audioLanguage": "", "subtitleLanguage": "", "subtitleMode": "forced"}
	with := func(v any) map[string]any {
		m := map[string]any{"watchOrderList": v}
		for k, x := range base {
			m[k] = x
		}
		return m
	}
	if p = c.do("PUT", "/api/v1/me/prefs", with(false), 200); p["watchOrderList"] != false {
		t.Fatalf("own choice: %v", p)
	}
	if p = c.do("PUT", "/api/v1/me/prefs", base, 200); p["watchOrderList"] != false {
		t.Fatalf("kept when left out: %v", p)
	}
	c.do("PUT", "/api/v1/me/prefs", with("yes"), 422)
	if p = c.do("PUT", "/api/v1/me/prefs", with(nil), 200); p["watchOrderList"] != nil || p["serverWatchOrderList"] != true {
		t.Fatalf("back to the server's: %v", p)
	}
}
