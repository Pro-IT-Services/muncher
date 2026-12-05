package app

import (
	"net/http"
	"path/filepath"
	"testing"

	"muncher/internal/testmedia"
)

// Player preferences are checked on the way in, and an admin's quality
// ceiling holds in the playback decision: the client can ask for less, never
// more, and a request that only claims to come from the home network (a
// forwarded header from a proxy nobody trusted) gets the outside ceiling.
func TestPlayerPrefsAndQualityCeiling(t *testing.T) {
	testmedia.Require(t)
	owner, _, stop := setUp(t)
	defer stop()

	media := t.TempDir()
	testmedia.Make(t, filepath.Join(media, "Wide (2020)", "Wide (2020).mp4"), testmedia.Options{Seconds: 3, Audio: true, Size: "1280x720"})
	lib := owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Movies", "kind": "movie", "paths": []string{media}}, 201)
	waitIdle(t, owner)
	movieID := idsByTitle(t, owner, lib["id"].(string))["Wide"]
	if movieID == "" {
		t.Fatal("movie not found")
	}

	// Home may use up to 1080p, outside only 480p.
	u := owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "viewer", "password": "viewers long passphrase",
		"maxQualityHome": "1080p", "maxQualityAway": "480p"}, 201)
	if u["maxQualityHome"] != "1080p" || u["maxQualityAway"] != "480p" {
		t.Fatalf("created: %v", u)
	}
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "bad", "password": "bad users long passphrase", "maxQualityAway": "8k"}, 422)
	owner.do("PATCH", "/api/v1/admin/users/"+u["id"].(string), map[string]any{"maxQualityHome": "4k"}, 422)

	home := signIn(t, owner, "viewer", "viewers long passphrase")
	away := signIn(t, owner, "viewer", "viewers long passphrase")
	away.remote = true // a forwarded header the server does not believe

	// Defaults, and what the person is told about their limits.
	p := home.do("GET", "/api/v1/me/prefs", nil, 200)
	if p["stillWatchingAfter"] != float64(3) || p["skipBackSeconds"] != float64(10) || p["skipForwardSeconds"] != float64(10) ||
		p["defaultQualityHome"] != "1080p" || p["maxQualityHome"] != "1080p" || p["maxQualityAway"] != "480p" || p["homeNetwork"] != true {
		t.Fatalf("defaults: %v", p)
	}
	if p := away.do("GET", "/api/v1/me/prefs", nil, 200); p["homeNetwork"] != false {
		t.Fatalf("a claimed address made the visitor local: %v", p)
	}

	// Validation.
	base := func(extra map[string]any) map[string]any {
		m := map[string]any{"audioLanguage": "", "subtitleLanguage": "", "subtitleMode": "forced"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	for _, bad := range map[string]map[string]any{
		"asks too early":         {"stillWatchingAfter": -1},
		"asks too late":          {"stillWatchingAfter": 21},
		"skip back too short":    {"skipBackSeconds": 4},
		"skip back too long":     {"skipBackSeconds": 61},
		"skip forward too short": {"skipForwardSeconds": 0},
		"skip forward too long":  {"skipForwardSeconds": 600},
		"unknown level":          {"defaultQualityHome": "4k"},
		"above the home ceiling": {"defaultQualityHome": "original"},
		"above the away ceiling": {"defaultQualityAway": "720p"},
	} {
		home.do("PUT", "/api/v1/me/prefs", base(bad), 422)
	}
	p = home.do("PUT", "/api/v1/me/prefs", base(map[string]any{"stillWatchingAfter": 0, "skipBackSeconds": 5, "skipForwardSeconds": 60,
		"defaultQualityHome": "720p", "defaultQualityAway": "480p"}), 200)
	if p["stillWatchingAfter"] != float64(0) || p["skipBackSeconds"] != float64(5) || p["skipForwardSeconds"] != float64(60) ||
		p["defaultQualityHome"] != "720p" || p["defaultQualityAway"] != "480p" {
		t.Fatalf("saved: %v", p)
	}
	// Left out: kept.
	p = home.do("PUT", "/api/v1/me/prefs", base(nil), 200)
	if p["skipForwardSeconds"] != float64(60) || p["defaultQualityHome"] != "720p" {
		t.Fatalf("kept: %v", p)
	}
	// The read-only parts sent back as received are fine, and cannot be changed by a person.
	home.do("PUT", "/api/v1/me/prefs", base(map[string]any{"maxQualityHome": "original", "maxQualityAway": "original", "homeNetwork": false}), 200)
	if p := home.do("GET", "/api/v1/me/prefs", nil, 200); p["maxQualityAway"] != "480p" {
		t.Fatalf("a person raised their own ceiling: %v", p)
	}
	// Nor through the admin routes.
	home.do("PATCH", "/api/v1/admin/users/"+u["id"].(string), map[string]any{"maxQualityAway": ""}, http.StatusForbidden)

	// Home, asking for nothing: the person's own default (720p), within 1080p.
	run := home.do("POST", "/api/v1/items/"+movieID+"/playback", map[string]any{"profileName": "chrome"}, 200)
	if run["quality"] != "720p" {
		t.Fatalf("home default: %v", run)
	}
	home.do("POST", "/api/v1/playback/stop", map[string]any{"playId": run["playId"], "positionMs": 0}, 204)
	// Home, asking for the original: 1080p is the most it gets, and a 720p file plays as it is.
	run = home.do("POST", "/api/v1/items/"+movieID+"/playback", map[string]any{"profileName": "chrome", "quality": "original"}, 200)
	if run["quality"] != "1080p" || run["method"] != "direct" {
		t.Fatalf("home original: %v", run)
	}
	home.do("POST", "/api/v1/playback/stop", map[string]any{"playId": run["playId"], "positionMs": 0}, 204)

	// Outside, whatever is asked: 480p, so the 720p picture is converted.
	for name, req := range map[string]map[string]any{
		"nothing":      {"profileName": "chrome"},
		"original":     {"profileName": "chrome", "quality": "original"},
		"raw limits":   {"profileName": "chrome", "maxBitrate": 0, "maxWidth": 7680},
		"huge bitrate": {"profileName": "chrome", "maxBitrate": 900_000_000},
	} {
		run = away.do("POST", "/api/v1/items/"+movieID+"/playback", req, 200)
		v, _ := run["video"].(map[string]any)
		if run["method"] != "transcode" || run["quality"] != "480p" || v == nil || v["width"].(float64) > 854 {
			t.Fatalf("outside, %s: %v", name, run)
		}
		away.do("POST", "/api/v1/playback/stop", map[string]any{"playId": run["playId"], "positionMs": 0}, 204)
	}
	away.do("POST", "/api/v1/items/"+movieID+"/playback", map[string]any{"profileName": "chrome", "quality": "bogus"}, 422)

	// The owner is not limited, from anywhere.
	run = owner.do("POST", "/api/v1/items/"+movieID+"/playback", map[string]any{"profileName": "chrome", "quality": "original"}, 200)
	if run["method"] != "direct" || run["quality"] != "original" {
		t.Fatalf("owner: %v", run)
	}
	owner.do("POST", "/api/v1/playback/stop", map[string]any{"playId": run["playId"], "positionMs": 0}, 204)

	// Audio format badges are in the item API for audio streams only.
	var item struct {
		Versions []struct {
			Files []struct {
				ID      string `json:"id"`
				Streams []struct {
					Kind        string `json:"kind"`
					AudioFormat string `json:"audioFormat"`
				} `json:"streams"`
			} `json:"files"`
		} `json:"versions"`
	}
	getJSON(t, owner, "/api/v1/items/"+movieID, &item)
	for _, s := range item.Versions[0].Files[0].Streams {
		if s.AudioFormat != "" {
			t.Fatalf("an AAC test track got the badge %q (%s)", s.AudioFormat, s.Kind)
		}
	}

	// The original file is not a way around the ceiling: refused outside,
	// sent at home (within 1080p) and to the owner.
	raw := func(c *client) int {
		req, _ := http.NewRequest("GET", c.base+"/api/v1/files/"+item.Versions[0].Files[0].ID+"/stream", nil)
		if c.remote {
			req.Header.Set("X-Forwarded-For", "203.0.113.9")
		}
		resp, err := c.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := raw(away); got != http.StatusForbidden {
		t.Fatalf("raw stream outside: %d", got)
	}
	if got := raw(home); got != http.StatusOK {
		t.Fatalf("raw stream at home: %d", got)
	}
	if got := raw(owner); got != http.StatusOK {
		t.Fatalf("raw stream for the owner: %d", got)
	}
}
