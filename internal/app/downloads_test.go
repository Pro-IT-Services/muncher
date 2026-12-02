package app

import (
	"bytes"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"muncher/internal/testmedia"
)

// TestDownloads takes a file as it is and a smaller copy made with FFmpeg,
// checks who may, and that copies belong to their owner.
func TestDownloads(t *testing.T) {
	testmedia.Require(t)
	t.Setenv("MUNCHER_TMDB_KEY", "")
	owner, _, stop := setUp(t)
	defer stop()
	media := t.TempDir()
	movies := filepath.Join(media, "Movies")
	testmedia.Make(t, filepath.Join(movies, "Clip (2024)", "clip.mp4"), testmedia.Options{Seconds: 2, Audio: true, Size: "640x360"})
	lib := owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Movies", "kind": "movie", "paths": []string{movies}}, 201)["id"].(string)
	waitIdle(t, owner)
	clip := idsByTitle(t, owner, lib)["Clip"]
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "alice", "password": "alices long passphrase"}, 201)
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "kid", "password": "kids long passphrase", "role": "child"}, 201)
	alice := signIn(t, owner, "alice", "alices long passphrase")
	kid := signIn(t, owner, "kid", "kids long passphrase")

	detail := alice.do("GET", "/api/v1/items/"+clip, nil, 200)
	fileID := detail["versions"].([]any)[0].(map[string]any)["files"].([]any)[0].(map[string]any)["id"].(string)

	// The file as it is, named after the title.
	resp, err := alice.http.Get(alice.base + "/api/v1/files/" + fileID + "/download")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Disposition"), `filename="Clip (2024).mp4"`) || len(body) == 0 {
		t.Fatalf("original: %d %q", resp.StatusCode, resp.Header.Get("Content-Disposition"))
	}
	kid.do("GET", "/api/v1/files/"+fileID+"/download", nil, 403) // children may not by default
	if r := kid.do("GET", "/api/v1/me/downloads", nil, 200); r["files"] != false {
		t.Fatalf("kid rights: %v", r)
	}

	// A smaller copy.
	alice.do("POST", "/api/v1/items/"+clip+"/downloads", map[string]any{"quality": "4K"}, 422)
	d := alice.do("POST", "/api/v1/items/"+clip+"/downloads", map[string]any{"quality": "480p"}, 202)
	id := d["id"].(string)
	if d["state"] != "queued" || d["fileName"] != "Clip (2024) 480p.mp4" {
		t.Fatalf("download: %v", d)
	}
	waitIdle(t, owner)
	mine := alice.do("GET", "/api/v1/me/downloads", nil, 200)
	got := mine["items"].([]any)[0].(map[string]any)
	if got["state"] != "ready" || got["progress"] != 1.0 || got["size"] == nil || mine["copies"] != true {
		t.Fatalf("after converting: %v", mine)
	}
	resp, err = alice.http.Get(alice.base + "/api/v1/downloads/" + id + "/file")
	if err != nil {
		t.Fatal(err)
	}
	mp4, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "video/mp4" || !bytes.Contains(mp4[:64], []byte("ftyp")) {
		t.Fatalf("copy: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	kid.do("GET", "/api/v1/downloads/"+id+"/file", nil, 404) // not theirs
	kid.do("DELETE", "/api/v1/downloads/"+id, nil, 404)

	// Through the Jellyfin-compatible API too.
	if code := jfDownloadStatus(t, owner, alice, clip); code != 200 {
		t.Fatalf("jellyfin download: %d", code)
	}

	// Switched off for users.
	st := owner.do("GET", "/api/v1/admin/settings/downloads", nil, 200)["settings"].(map[string]any)
	st["usersCan"] = false
	owner.do("PUT", "/api/v1/admin/settings/downloads", st, 200)
	alice.do("GET", "/api/v1/files/"+fileID+"/download", nil, 403)
	alice.do("POST", "/api/v1/items/"+clip+"/downloads", map[string]any{"quality": "720p"}, 403)
	alice.do("GET", "/api/v1/downloads/"+id+"/file", nil, 403) // an earlier copy is no way round it
	st["usersCan"] = true
	owner.do("PUT", "/api/v1/admin/settings/downloads", st, 200)
	// Nor is it once the library is no longer hers.
	aliceID := alice.do("GET", "/api/v1/auth/me", nil, 200)["id"].(string)
	owner.do("PATCH", "/api/v1/admin/users/"+aliceID, map[string]any{"allLibraries": false, "libraryIds": []string{}}, 200)
	alice.do("GET", "/api/v1/downloads/"+id+"/file", nil, 404)
	st["usersCan"] = false
	st["keepDays"] = 0
	owner.do("PUT", "/api/v1/admin/settings/downloads", st, 422)

	alice.do("DELETE", "/api/v1/downloads/"+id, nil, 204)
	alice.do("GET", "/api/v1/downloads/"+id+"/file", nil, 404)
}

// jfDownloadStatus signs alice in through a Jellyfin login on the main
// handler's sibling and fetches /Items/{id}/Download; the API runs only
// when switched on, so it is switched on here.
func jfDownloadStatus(t *testing.T, owner, alice *client, itemID string) int {
	t.Helper()
	st := owner.do("PUT", "/api/v1/admin/settings/jellyfin", map[string]any{"enabled": true, "port": 18096}, 200)
	if st["running"] != true {
		t.Skipf("port 18096 unavailable: %v", st["error"])
	}
	defer owner.do("PUT", "/api/v1/admin/settings/jellyfin", map[string]any{"enabled": false, "port": 18096}, 200)
	app := &jfClient{t: t, base: "http://127.0.0.1:18096", app: "Findroid", device: "Phone", deviceID: "p1"}
	auth := app.do("POST", "/Users/AuthenticateByName", map[string]any{"Username": "alice", "Pw": "alices long passphrase"}, 200)
	app.token = auth["AccessToken"].(string)
	if auth["User"].(map[string]any)["Policy"].(map[string]any)["EnableContentDownloading"] != true {
		t.Fatalf("policy: %v", auth["User"])
	}
	resp, _ := app.raw(http.MethodGet, "/Items/"+strings.ReplaceAll(itemID, "-", "")+"/Download", nil, nil)
	return resp.StatusCode
}
