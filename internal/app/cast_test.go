package app

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"muncher/internal/testmedia"
)

// TestCast: casting is off until switched on; a cast's addresses open its
// file and subtitle without a sign-in, from any origin, and nothing else.
func TestCast(t *testing.T) {
	testmedia.Require(t)
	t.Setenv("MUNCHER_TMDB_KEY", "")
	owner, _, stop := setUp(t)
	defer stop()
	media := t.TempDir()
	testmedia.Make(t, filepath.Join(media, "Clip (2024)", "clip.mp4"), testmedia.Options{Seconds: 2, Audio: true})
	os.WriteFile(filepath.Join(media, "Clip (2024)", "clip.en.srt"), []byte("1\n00:00:00,500 --> 00:00:01,500\nHello\n"), 0o644)
	lib := owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Movies", "kind": "movie", "paths": []string{media}}, 201)["id"].(string)
	waitIdle(t, owner)
	clip := idsByTitle(t, owner, lib)["Clip"]
	detail := owner.do("GET", "/api/v1/items/"+clip, nil, 200)
	var subID string
	for _, s := range detail["versions"].([]any)[0].(map[string]any)["files"].([]any)[0].(map[string]any)["streams"].([]any) {
		if m := s.(map[string]any); m["kind"] == "subtitle" {
			subID = m["id"].(string)
		}
	}

	owner.do("POST", "/api/v1/items/"+clip+"/cast", map[string]any{}, 403) // off
	if info := owner.do("GET", "/api/v1/system/info", nil, 200); info["cast"] != false {
		t.Fatalf("info: %v", info)
	}
	owner.do("PUT", "/api/v1/admin/settings/cast", map[string]any{"enabled": true, "address": "not a url"}, 422)
	owner.do("PUT", "/api/v1/admin/settings/cast", map[string]any{"enabled": true, "address": "http://192.168.1.10:8585"}, 200)
	resp, err := http.Get(owner.base + "/api/v1/system/info")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "https://www.gstatic.com") {
		t.Fatalf("CSP without Google's Cast script: %s", resp.Header.Get("Content-Security-Policy"))
	}

	cast := owner.do("POST", "/api/v1/items/"+clip+"/cast", map[string]any{"subtitleStreamId": subID}, 200)
	if cast["method"] != "direct" || cast["contentType"] != "video/mp4" || cast["subtitleUrl"] == nil {
		t.Fatalf("cast: %v", cast)
	}
	get := func(path string, hdr map[string]string) (*http.Response, []byte) {
		req, _ := http.NewRequest("GET", owner.base+path, nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req) // no cookies: as a Chromecast
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, b
	}
	resp, body := get(cast["url"].(string), map[string]string{"Range": "bytes=0-9", "Origin": "https://www.gstatic.com"})
	if resp.StatusCode != 206 || len(body) != 10 || resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("cast file: %d %d %q", resp.StatusCode, len(body), resp.Header.Get("Access-Control-Allow-Origin"))
	}
	if resp, body = get(cast["subtitleUrl"].(string), nil); resp.StatusCode != 200 || !strings.Contains(string(body), "Hello") {
		t.Fatalf("cast subtitle: %d %s", resp.StatusCode, body)
	}
	url := cast["url"].(string)
	tampered := strings.Replace(url, "/file", "x/file", 1)
	if resp, _ = get(tampered, nil); resp.StatusCode != 404 {
		t.Fatalf("tampered token: %d", resp.StatusCode)
	}
	if resp, _ = get(strings.Replace(url, "/file", "/hls/master.m3u8", 1), nil); resp.StatusCode != 404 {
		t.Fatalf("a file token opened a stream: %d", resp.StatusCode)
	}
	req, _ := http.NewRequest("OPTIONS", owner.base+url, nil)
	req.Header.Set("Origin", "https://www.gstatic.com")
	req.Header.Set("Access-Control-Request-Method", "GET")
	if r, err := http.DefaultClient.Do(req); err != nil || r.StatusCode != 204 || r.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("preflight: %v %v", r, err)
	}

	// Stopping a cast ends its addresses; so does switching casting off.
	owner.do("POST", "/api/v1/playback/stop", map[string]any{"playId": cast["playId"]}, 204)
	if resp, _ = get(url, nil); resp.StatusCode != 404 {
		t.Fatalf("stopped cast still open: %d", resp.StatusCode)
	}
	again := owner.do("POST", "/api/v1/items/"+clip+"/cast", map[string]any{}, 200)
	if resp, _ = get(again["url"].(string), nil); resp.StatusCode != 200 {
		t.Fatalf("new cast: %d", resp.StatusCode)
	}
	owner.do("PUT", "/api/v1/admin/settings/cast", map[string]any{"enabled": false, "address": ""}, 200)
	if resp, _ = get(again["url"].(string), nil); resp.StatusCode != 404 {
		t.Fatalf("cast open after switching off: %d", resp.StatusCode)
	}
	owner.do("PUT", "/api/v1/admin/settings/cast", map[string]any{"enabled": true, "address": ""}, 200)
	if resp, _ = get(again["url"].(string), nil); resp.StatusCode != 404 {
		t.Fatalf("old cast open after switching on again: %d", resp.StatusCode)
	}

	// Someone who may not see the title cannot cast it.
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "bob", "password": "bobs long passphrase",
		"allLibraries": false, "libraryIds": []string{}}, 201)
	bob := signIn(t, owner, "bob", "bobs long passphrase")
	bob.do("POST", "/api/v1/items/"+clip+"/cast", map[string]any{}, 404)

	// Nor end someone else's cast by stopping its play.
	mine := owner.do("POST", "/api/v1/items/"+clip+"/cast", map[string]any{}, 200)
	bob.do("POST", "/api/v1/playback/stop", map[string]any{"playId": mine["playId"]}, 204)
	if resp, _ = get(mine["url"].(string), nil); resp.StatusCode != 200 {
		t.Fatalf("another user ended the cast: %d", resp.StatusCode)
	}
	owner.do("POST", "/api/v1/playback/stop", map[string]any{"playId": mine["playId"]}, 204)

	// A cast ends once two-factor sign-in is required of the one casting.
	carolID := owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "carol", "password": "carols long passphrase"}, 201)["id"].(string)
	carol := signIn(t, owner, "carol", "carols long passphrase")
	hers := carol.do("POST", "/api/v1/items/"+clip+"/cast", map[string]any{}, 200)
	if resp, _ = get(hers["url"].(string), nil); resp.StatusCode != 200 {
		t.Fatalf("carol's cast: %d", resp.StatusCode)
	}
	owner.do("PUT", "/api/v1/admin/users/"+carolID+"/rights", map[string]any{"requireTwoFactor": true}, 200)
	if resp, _ = get(hers["url"].(string), nil); resp.StatusCode != 404 {
		t.Fatalf("carol's cast once two-factor sign-in is required: %d", resp.StatusCode)
	}
}
