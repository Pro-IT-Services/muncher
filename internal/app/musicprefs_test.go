package app

import "testing"

// The music player's loudness and gapless settings are kept with the
// person's preferences: defaults, validation, round trip, kept when a PUT
// leaves them out.
func TestMusicPrefs(t *testing.T) {
	owner, _, stop := setUp(t)
	defer stop()

	base := func(extra map[string]any) map[string]any {
		m := map[string]any{"audioLanguage": "", "subtitleLanguage": "", "subtitleMode": "forced"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}

	p := owner.do("GET", "/api/v1/me/prefs", nil, 200)
	if p["replayGainMode"] != "auto" || p["untaggedGainDb"] != float64(-6) || p["gapless"] != true || p["musicSettingsSaved"] != false {
		t.Fatalf("defaults: %v", p)
	}

	for name, bad := range map[string]map[string]any{
		"unknown mode":   {"replayGainMode": "loud"},
		"empty mode":     {"replayGainMode": ""},
		"level too low":  {"untaggedGainDb": -21},
		"level too high": {"untaggedGainDb": 1},
	} {
		t.Run(name, func(t *testing.T) { owner.do("PUT", "/api/v1/me/prefs", base(bad), 422) })
	}
	if p := owner.do("GET", "/api/v1/me/prefs", nil, 200); p["musicSettingsSaved"] != false {
		t.Fatalf("a refused change was saved: %v", p)
	}

	p = owner.do("PUT", "/api/v1/me/prefs", base(map[string]any{"replayGainMode": "album", "untaggedGainDb": -20, "gapless": false}), 200)
	if p["replayGainMode"] != "album" || p["untaggedGainDb"] != float64(-20) || p["gapless"] != false || p["musicSettingsSaved"] != true {
		t.Fatalf("saved: %v", p)
	}
	// The bounds themselves are fine; left out keeps.
	owner.do("PUT", "/api/v1/me/prefs", base(map[string]any{"untaggedGainDb": 0}), 200)
	p = owner.do("GET", "/api/v1/me/prefs", nil, 200)
	if p["replayGainMode"] != "album" || p["untaggedGainDb"] != float64(0) || p["gapless"] != false {
		t.Fatalf("kept: %v", p)
	}
	// The read-only flag sent back is ignored.
	owner.do("PUT", "/api/v1/me/prefs", base(map[string]any{"musicSettingsSaved": false}), 200)
	if p := owner.do("GET", "/api/v1/me/prefs", nil, 200); p["musicSettingsSaved"] != true {
		t.Fatalf("flag changed by a PUT: %v", p)
	}
}
