package app

import "testing"

// The server's subtitle look is the default; a viewer can choose their own,
// keep it while changing other preferences, and go back to the server's.
func TestSubtitleStyle(t *testing.T) {
	c, _, stop := setUp(t)
	defer stop()

	p := c.do("GET", "/api/v1/me/prefs", nil, 200)
	server, _ := p["serverSubtitleStyle"].(map[string]any)
	if p["subtitleStyle"] != nil || server["position"] != float64(8) || server["size"] != float64(100) || server["outline"] != true {
		t.Fatalf("defaults: %v", p)
	}

	// The admin moves subtitles higher for everyone.
	settings := c.do("GET", "/api/v1/admin/settings/playback", nil, 200)["settings"].(map[string]any)
	sub := settings["subtitles"].(map[string]any)
	sub["position"], sub["background"] = 12, 60
	c.do("PUT", "/api/v1/admin/settings/playback", settings, 200)
	sub["size"] = 500
	c.do("PUT", "/api/v1/admin/settings/playback", settings, 422)
	// A client that does not know the look leaves it out: it is kept.
	delete(settings, "subtitles")
	c.do("PUT", "/api/v1/admin/settings/playback", settings, 200)
	p = c.do("GET", "/api/v1/me/prefs", nil, 200)
	if s := p["serverSubtitleStyle"].(map[string]any); s["position"] != float64(12) || s["background"] != float64(60) {
		t.Fatalf("server style: %v", s)
	}

	// The viewer's own look.
	own := map[string]any{"size": 140, "position": 20, "color": "yellow", "background": 0, "outline": true, "font": "serif"}
	p = c.do("PUT", "/api/v1/me/prefs", map[string]any{"audioLanguage": "", "subtitleLanguage": "sk", "subtitleMode": "always", "subtitleStyle": own}, 200)
	if s, _ := p["subtitleStyle"].(map[string]any); s["color"] != "yellow" || s["size"] != float64(140) {
		t.Fatalf("own style: %v", p)
	}
	bad := map[string]any{"size": 140, "position": 20, "color": "pink", "background": 0, "outline": true, "font": "serif"}
	c.do("PUT", "/api/v1/me/prefs", map[string]any{"subtitleMode": "always", "subtitleStyle": bad}, 422)

	// Saving other preferences without it keeps it.
	c.do("PUT", "/api/v1/me/prefs", map[string]any{"audioLanguage": "en", "subtitleLanguage": "sk", "subtitleMode": "always"}, 200)
	if s, _ := c.do("GET", "/api/v1/me/prefs", nil, 200)["subtitleStyle"].(map[string]any); s["font"] != "serif" {
		t.Fatalf("own style lost: %v", s)
	}
	// null: back to the server's.
	p = c.do("PUT", "/api/v1/me/prefs", map[string]any{"audioLanguage": "en", "subtitleLanguage": "sk", "subtitleMode": "always", "subtitleStyle": nil}, 200)
	if p["subtitleStyle"] != nil || p["audioLanguage"] != "en" {
		t.Fatalf("after reset: %v", p)
	}
}
