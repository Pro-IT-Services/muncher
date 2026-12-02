package app

import "testing"

// TestFeaturesAndNav: admins switch problem reports and playlists off for
// everyone (their API closes, system info says so); each person keeps their
// own top-bar order and hidden places.
func TestFeaturesAndNav(t *testing.T) {
	owner, _, stop := setUp(t)
	defer stop()
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "dad", "password": "dads long passphrase"}, 201)
	dad := signIn(t, owner, "dad", "dads long passphrase")

	// Everything is on to begin with.
	if f := owner.do("GET", "/api/v1/system/info", nil, 200)["features"].(map[string]any); f["issues"] != true || f["playlists"] != true {
		t.Fatalf("features: %v", f)
	}
	owner.do("GET", "/api/v1/issues", nil, 200)
	dad.do("GET", "/api/v1/playlists", nil, 200)

	dad.do("PUT", "/api/v1/admin/settings/features", map[string]any{"issues": false}, 403)
	// A partial change keeps the other switch.
	f := owner.do("PUT", "/api/v1/admin/settings/features", map[string]any{"issues": false}, 200)
	if f["issues"] != false || f["playlists"] != true {
		t.Fatalf("after switching problems off: %v", f)
	}
	owner.do("GET", "/api/v1/issues", nil, 404)
	dad.do("GET", "/api/v1/issues", nil, 404)
	dad.do("GET", "/api/v1/playlists", nil, 200)
	owner.do("PUT", "/api/v1/admin/settings/features", map[string]any{"playlists": false}, 200)
	dad.do("GET", "/api/v1/playlists", nil, 404)
	dad.do("POST", "/api/v1/playlists", map[string]any{"name": "Mix"}, 404)
	if f := dad.do("GET", "/api/v1/system/info", nil, 200)["features"].(map[string]any); f["issues"] != false || f["playlists"] != false {
		t.Fatalf("features seen by others: %v", f)
	}
	owner.do("PUT", "/api/v1/admin/settings/features", map[string]any{"issues": true, "playlists": true}, 200)
	dad.do("GET", "/api/v1/playlists", nil, 200)

	// The top bar: saved per person, returned with the account, and other
	// preferences stay.
	dad.do("PUT", "/api/v1/me/prefs", map[string]any{"audioLanguage": "sk", "subtitleLanguage": "", "subtitleMode": "off"}, 200)
	me := dad.do("PATCH", "/api/v1/me", map[string]any{"nav": map[string]any{"order": []string{"requests", "home"}, "hidden": []string{"discover"}}}, 200)
	nav := me["nav"].(map[string]any)
	if nav["order"].([]any)[0] != "requests" || nav["hidden"].([]any)[0] != "discover" {
		t.Fatalf("nav: %v", nav)
	}
	if got := dad.do("GET", "/api/v1/auth/me", nil, 200)["nav"].(map[string]any); len(got["order"].([]any)) != 2 {
		t.Fatalf("nav after reload: %v", got)
	}
	if p := dad.do("GET", "/api/v1/me/prefs", nil, 200); p["audioLanguage"] != "sk" || p["subtitleMode"] != "off" {
		t.Fatalf("prefs lost: %v", p)
	}
	// Saving playback preferences keeps the bar.
	dad.do("PUT", "/api/v1/me/prefs", map[string]any{"audioLanguage": "cs", "subtitleLanguage": "", "subtitleMode": "off"}, 200)
	if got := dad.do("GET", "/api/v1/auth/me", nil, 200)["nav"].(map[string]any); len(got["hidden"].([]any)) != 1 {
		t.Fatalf("nav after saving prefs: %v", got)
	}
	// Someone else's bar is untouched; a new account has an empty one.
	if got := owner.do("GET", "/api/v1/auth/me", nil, 200)["nav"].(map[string]any); len(got["order"].([]any)) != 0 || len(got["hidden"].([]any)) != 0 {
		t.Fatalf("owner's nav: %v", got)
	}
	dad.do("PATCH", "/api/v1/me", map[string]any{"nav": map[string]any{"order": []string{""}}}, 422)
}
