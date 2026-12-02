package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// waitBatch waits until a batch reaches a state (or fails).
func waitBatch(t *testing.T, c *client, id, want string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		b := c.do("GET", "/api/v1/admin/manager/batches/"+id, nil, 200)
		switch b["state"] {
		case want, "failed":
			waitIdle(t, c) // and the rescan after it
			return b
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("batch did not finish")
	return nil
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func TestManagerAPI(t *testing.T) {
	// A stand-in OpenSubtitles.
	var subs *httptest.Server
	subs = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/login":
			json.NewEncoder(w).Encode(map[string]any{"token": "tok"})
		case "/api/v1/subtitles":
			json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"attributes": map[string]any{
				"language": "sk", "release": "Heat.1995", "moviehash_match": true, "files": []any{map[string]any{"file_id": 7}}}}}})
		case "/api/v1/download":
			json.NewEncoder(w).Encode(map[string]any{"link": subs.URL + "/f.srt"})
		case "/f.srt":
			w.Write([]byte("1\n00:00:01,000 --> 00:00:02,000\nAhoj\n"))
		}
	}))
	defer subs.Close()
	t.Setenv("MUNCHER_OPENSUBTITLES_URL", subs.URL+"/api/v1")
	t.Setenv("MUNCHER_TMDB_KEY", "")

	c, _, stop := setUp(t)
	defer stop()
	media := t.TempDir()
	movies := filepath.Join(media, "Movies")
	film := func(dir, title, year string) {
		os.MkdirAll(filepath.Join(movies, dir), 0o755)
		os.WriteFile(filepath.Join(movies, dir, dir+".mkv"), []byte("not really a video "+dir), 0o644)
		os.WriteFile(filepath.Join(movies, dir, dir+".nfo"), []byte("<movie><title>"+title+"</title><year>"+year+"</year><mpaa>R</mpaa></movie>"), 0o644)
	}
	film("heat.1995", "Heat", "1995")
	film("Alien.1979.1080p", "Alien", "1979")
	lib := c.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Movies", "kind": "movie", "paths": []string{movies}}, 201)["id"].(string)
	waitIdle(t, c)
	ids := idsByTitle(t, c, lib)
	c.do("POST", "/api/v1/items/"+ids["Heat"]+"/progress", map[string]any{"positionMs": 600_000, "durationMs": 6_000_000}, 200)

	// Read-only by default: plans can be looked at, not applied.
	st := c.do("GET", "/api/v1/admin/libraries/"+lib+"/manager", nil, 200)
	if st["writeMode"] != "readonly" || !strings.Contains(st["examples"].(map[string]any)["movie"].(string), "Blade Runner (1982)") {
		t.Fatalf("settings: %v", st)
	}
	plan := c.do("POST", "/api/v1/admin/libraries/"+lib+"/manager/rename", nil, 201)
	batch := plan["batch"].(map[string]any)
	ops := batch["ops"].([]any)
	if len(ops) == 0 || !strings.Contains(ops[0].(map[string]any)["dst"].(string), "(") {
		t.Fatalf("plan: %v", batch)
	}
	for _, o := range ops {
		if strings.HasPrefix(o.(map[string]any)["src"].(string), "/") {
			t.Fatal("plans show paths relative to the library")
		}
	}
	bid := batch["id"].(string)
	c.do("POST", "/api/v1/admin/manager/batches/"+bid+"/apply", nil, 409)

	// Managed: apply. Titles and watch state survive the rename.
	c.do("PUT", "/api/v1/admin/libraries/"+lib+"/manager", map[string]any{"writeMode": "managed", "templates": map[string]any{"movieFile": "{title} ({year}) {bogus}"}}, 422)
	c.do("PUT", "/api/v1/admin/libraries/"+lib+"/manager", map[string]any{"writeMode": "managed", "templates": map[string]any{}}, 200)
	c.do("POST", "/api/v1/admin/manager/batches/"+bid+"/apply", nil, 202)
	if b := waitBatch(t, c, bid, "done"); b["state"] != "done" {
		t.Fatalf("apply: %v", b)
	}
	if !exists(filepath.Join(movies, "Heat (1995)", "Heat (1995).mkv")) || !exists(filepath.Join(movies, "Heat (1995)", "Heat (1995).nfo")) ||
		!exists(filepath.Join(movies, "Alien (1979)", "Alien (1979).mkv")) {
		t.Fatal("files not renamed")
	}
	after := idsByTitle(t, c, lib)
	if after["Heat"] != ids["Heat"] || after["Alien"] != ids["Alien"] {
		t.Fatalf("titles changed identity: %v vs %v", after, ids)
	}
	if d := c.do("GET", "/api/v1/items/"+ids["Heat"], nil, 200); d["userData"].(map[string]any)["positionMs"] != float64(600_000) {
		t.Fatalf("watch state lost: %v", d["userData"])
	}
	c.do("POST", "/api/v1/admin/manager/batches/"+bid+"/apply", nil, 409) // done already

	// Undo.
	c.do("POST", "/api/v1/admin/manager/batches/"+bid+"/undo", nil, 202)
	if b := waitBatch(t, c, bid, "undone"); b["state"] != "undone" {
		t.Fatalf("undo: %v", b)
	}
	if !exists(filepath.Join(movies, "heat.1995", "heat.1995.mkv")) || exists(filepath.Join(movies, "Heat (1995)")) {
		t.Fatal("undo did not restore the files")
	}

	// A plan that is discarded leaves nothing behind.
	p2 := c.do("POST", "/api/v1/admin/libraries/"+lib+"/manager/rename", nil, 201)["batch"].(map[string]any)["id"].(string)
	c.do("DELETE", "/api/v1/admin/manager/batches/"+p2, nil, 204)
	c.do("DELETE", "/api/v1/admin/manager/batches/"+bid, nil, 409) // applied once: kept for the record

	// Export NFO files.
	c.do("POST", "/api/v1/admin/libraries/"+lib+"/manager/export", map[string]any{}, 422)
	ex := c.do("POST", "/api/v1/admin/libraries/"+lib+"/manager/export", map[string]any{"nfo": true, "overwrite": true}, 201)
	eid := ex["batch"].(map[string]any)["id"].(string)
	c.do("POST", "/api/v1/admin/manager/batches/"+eid+"/apply", nil, 202)
	waitBatch(t, c, eid, "done")
	nfo, _ := os.ReadFile(filepath.Join(movies, "Alien.1979.1080p", "Alien.1979.1080p.nfo"))
	if !strings.Contains(string(nfo), "Written by Muncher") {
		t.Fatalf("nfo: %s", nfo)
	}

	// Reports and bulk edit.
	rep := c.do("GET", "/api/v1/admin/libraries/"+lib+"/reports?subtitleLanguage=sk&episodes=true", nil, 200)
	if rep["note"] == "" || len(rep["reports"].(map[string]any)["missing_subtitles"].([]any)) != 2 {
		t.Fatalf("reports: %v", rep)
	}
	be := c.do("POST", "/api/v1/admin/items/bulk", map[string]any{"itemIds": []string{ids["Heat"], ids["Alien"]}, "addGenres": []string{"Classic"}}, 200)
	if be["updated"] != float64(2) {
		t.Fatalf("bulk: %v", be)
	}
	var page itemPage
	getJSON(t, c, "/api/v1/libraries/"+lib+"/items?genre=Classic", &page)
	if page.Total != 2 {
		t.Fatalf("bulk-edited genre: %v", page)
	}

	// Subtitles from OpenSubtitles, saved next to the film.
	c.do("GET", "/api/v1/admin/items/"+ids["Heat"]+"/subtitles", nil, 409) // no account yet
	ss := c.do("PUT", "/api/v1/admin/settings/subtitles", map[string]any{"apiKey": "k", "username": "me", "password": "pw", "languages": []string{"sk"}}, 200)
	if ss["hasKey"] != true || ss["apiKey"] != nil {
		t.Fatalf("subtitle settings: %v", ss)
	}
	var found []map[string]any
	getJSON(t, c, "/api/v1/admin/items/"+ids["Heat"]+"/subtitles", &found)
	if len(found) != 1 || found[0]["fileId"] != float64(7) {
		t.Fatalf("search: %v", found)
	}
	dl := c.do("POST", "/api/v1/admin/items/"+ids["Heat"]+"/subtitles", map[string]any{"fileId": 7, "language": "sk"}, 202)
	waitBatch(t, c, dl["batchId"].(string), "done")
	if !exists(filepath.Join(movies, "heat.1995", "heat.1995.sk.srt")) {
		t.Fatal("subtitle not saved")
	}
}
