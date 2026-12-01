package app

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"muncher/internal/testmedia"
)

// waitJobs waits until no job is queued or running.
func waitJobs(t *testing.T, c *client) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		var list []map[string]any
		getJSON(t, c, "/api/v1/admin/jobs?limit=50", &list)
		busy := false
		for _, j := range list {
			if j["state"] == "queued" || j["state"] == "running" {
				if j["kind"] == "library.scan" || j["kind"] == "library.scan_all" {
					busy = true
				}
			}
			if j["kind"] == "library.scan" && j["state"] == "failed" {
				t.Fatalf("scan failed: %v", j["lastError"])
			}
		}
		if !busy {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("scan did not finish")
}

func TestLibraryBrowseStreamResume(t *testing.T) {
	testmedia.Require(t)
	c, _, stop := setUp(t)
	defer stop()

	media := t.TempDir()
	movies := filepath.Join(media, "Movies")
	testmedia.Make(t, filepath.Join(movies, "Clip (2024)", "Clip (2024).mp4"), testmedia.Options{Seconds: 2, Audio: true})
	os.WriteFile(filepath.Join(movies, "Clip (2024)", "Clip (2024).sk.srt"),
		[]byte("1\r\n00:00:00,500 --> 00:00:01,500\r\n\xc8au\r\n"), 0o644) // "Čau" in Windows-1250

	// Validation: relative, missing and overlapping folders are refused.
	c.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "X", "kind": "movie", "paths": []string{"relative/path"}}, 422)
	c.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "X", "kind": "movie", "paths": []string{filepath.Join(media, "nope")}}, 422)
	c.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "X", "kind": "opera", "paths": []string{movies}}, 422)

	lib := c.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Filmy", "kind": "movie", "paths": []string{movies}}, 201)
	libID := lib["id"].(string)
	c.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Y", "kind": "movie", "paths": []string{filepath.Join(movies, "Clip (2024)")}}, 422)
	waitJobs(t, c)

	var libs []map[string]any
	getJSON(t, c, "/api/v1/libraries", &libs)
	if len(libs) != 1 || libs[0]["counts"].(map[string]any)["movies"] != float64(1) {
		t.Fatalf("libraries: %v", libs)
	}
	var page struct {
		Total int              `json:"total"`
		Items []map[string]any `json:"items"`
	}
	getJSON(t, c, "/api/v1/libraries/"+libID+"/items?sort=added", &page)
	if page.Total != 1 || page.Items[0]["title"] != "Clip" {
		t.Fatalf("items: %+v", page)
	}
	itemID := page.Items[0]["id"].(string)
	c.do("GET", "/api/v1/libraries/"+libID+"/items?sort=popularity", nil, 400)

	var item struct {
		Title    string `json:"title"`
		Versions []struct {
			Label string `json:"label"`
			Files []struct {
				ID      string `json:"id"`
				Path    string `json:"path"`
				Streams []struct {
					ID     string `json:"id"`
					Kind   string `json:"kind"`
					WebVTT bool   `json:"webVtt"`
				} `json:"streams"`
			} `json:"files"`
		} `json:"versions"`
	}
	getJSON(t, c, "/api/v1/items/"+itemID, &item)
	if len(item.Versions) != 1 || item.Versions[0].Label == "" || len(item.Versions[0].Files) != 1 {
		t.Fatalf("item: %+v", item)
	}
	file := item.Versions[0].Files[0]
	if file.Path == "" {
		t.Fatal("admins should see file paths")
	}

	// Direct play: byte ranges work, so seeking works.
	req, _ := http.NewRequest("GET", c.base+"/api/v1/files/"+file.ID+"/stream", nil)
	req.Header.Set("Range", "bytes=0-99")
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 206 || len(body) != 100 || resp.Header.Get("Content-Type") != "video/mp4" {
		t.Fatalf("range request: %d, %d bytes, %s", resp.StatusCode, len(body), resp.Header.Get("Content-Type"))
	}
	c.do("GET", "/api/v1/files/not-a-file/stream", nil, 404)

	// External subtitle converted to WebVTT and UTF-8.
	var subID string
	for _, s := range file.Streams {
		if s.Kind == "subtitle" && s.WebVTT {
			subID = s.ID
		}
	}
	if subID == "" {
		t.Fatalf("no browser subtitle: %+v", file.Streams)
	}
	resp, _ = c.http.Get(c.base + "/api/v1/streams/" + subID + "/subtitle.vtt")
	vtt, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.HasPrefix(string(vtt), "WEBVTT") || !strings.Contains(string(vtt), "Čau") || !strings.Contains(string(vtt), "00:00:00.500") {
		t.Fatalf("vtt: %q", vtt)
	}

	// Resume: progress is kept and shows up in continue watching.
	c.do("POST", "/api/v1/items/"+itemID+"/progress", map[string]any{"positionMs": 1000}, 200) // < 30 s: not kept
	var home struct {
		Continue []map[string]any `json:"continueWatching"`
		Recent   []map[string]any `json:"recentlyAdded"`
	}
	getJSON(t, c, "/api/v1/home", &home)
	if len(home.Continue) != 0 || len(home.Recent) != 1 {
		t.Fatalf("home: %+v", home)
	}
	c.do("POST", "/api/v1/items/"+itemID+"/played", map[string]any{"played": true}, 204)
	getJSON(t, c, "/api/v1/libraries/"+libID+"/items", &page)
	if page.Items[0]["played"] != true {
		t.Fatal("not marked played")
	}

	// A file deleted on disk: hidden, then forgotten only on request.
	os.RemoveAll(filepath.Join(movies, "Clip (2024)"))
	c.do("POST", "/api/v1/admin/libraries/"+libID+"/scan", map[string]any{}, 202)
	waitJobs(t, c)
	// The library folder is now empty while the catalogue had files there:
	// treated as an offline drive, so nothing is marked missing.
	getJSON(t, c, "/api/v1/libraries/"+libID+"/items", &page)
	if page.Total != 1 {
		t.Fatalf("empty folder should be treated as offline: %+v", page)
	}
	testmedia.Make(t, filepath.Join(movies, "Other (2020).mp4"), testmedia.Options{})
	c.do("POST", "/api/v1/admin/libraries/"+libID+"/scan", map[string]any{}, 202)
	waitJobs(t, c)
	getJSON(t, c, "/api/v1/libraries/"+libID+"/items", &page)
	if page.Total != 1 || page.Items[0]["title"] != "Other" {
		t.Fatalf("after deletion: %+v", page)
	}
	removed := c.do("POST", "/api/v1/admin/libraries/"+libID+"/remove-missing", map[string]any{}, 200)
	if removed["removedItems"] != float64(1) {
		t.Fatalf("remove missing: %v", removed)
	}

	var folders struct {
		Dirs []map[string]any `json:"dirs"`
	}
	getJSON(t, c, "/api/v1/admin/folders?path="+media, &folders)
	if len(folders.Dirs) != 1 || folders.Dirs[0]["name"] != "Movies" {
		t.Fatalf("folders: %+v", folders)
	}
	c.do("DELETE", "/api/v1/admin/libraries/"+libID, nil, 204)
	if _, err := os.Stat(filepath.Join(movies, "Other (2020).mp4")); err != nil {
		t.Fatal("deleting a library touched files on disk")
	}
}
