package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"muncher/internal/metadata/tmdbfake"
	"muncher/internal/testmedia"
)

func getBody(t *testing.T, c *client, path string) (*http.Response, []byte) {
	t.Helper()
	resp, err := c.http.Get(c.base + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func decodeList(t *testing.T, c *client, path string) []map[string]any {
	t.Helper()
	resp, body := getBody(t, c, path)
	if resp.StatusCode != 200 {
		t.Fatalf("GET %s: %d %s", path, resp.StatusCode, body)
	}
	var out []map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("GET %s: %v %s", path, err, body)
	}
	return out
}

func itemTitlesOf(items []map[string]any) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it["title"].(string))
	}
	return out
}

// TestMusic: a music library from tagged files, matched on a MusicBrainz
// stand-in, browsed, played and put in playlists.
func TestMusic(t *testing.T) {
	testmedia.Require(t)
	fake := &tmdbfake.Server{}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	fake.ImageBase = srv.URL + "/img"
	t.Setenv("MUNCHER_TMDB_KEY", "")
	t.Setenv("MUNCHER_MUSICBRAINZ_URL", srv.URL+"/mb/ws/2")
	t.Setenv("MUNCHER_COVERART_URL", srv.URL+"/caa")
	owner, _, stop := setUp(t)
	defer stop()

	media := t.TempDir()
	ok := map[string]string{"artist": "Radiohead", "album_artist": "Radiohead", "album": "OK Computer", "date": "1997"}
	tags := func(base map[string]string, kv ...string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	testmedia.MakeAudio(t, filepath.Join(media, "Radiohead", "OK Computer", "01 Airbag.flac"),
		testmedia.AudioOptions{Seconds: 2, Tags: tags(ok, "title", "Airbag", "track", "1")})
	testmedia.MakeAudio(t, filepath.Join(media, "Radiohead", "OK Computer", "02 Paranoid Android.flac"),
		testmedia.AudioOptions{Seconds: 2, Hz: 330, Tags: tags(ok, "title", "Paranoid Android", "track", "2")})
	// Björk's album has its cover inside the file; an unknown album has one in the folder.
	testmedia.MakeAudio(t, filepath.Join(media, "Björk", "Homogenic", "01 Hunter.mp3"),
		testmedia.AudioOptions{Seconds: 1, Cover: true, Hz: 550, Tags: map[string]string{"artist": "Björk", "album": "Homogenic", "title": "Hunter", "track": "1"}})
	testmedia.MakeAudio(t, filepath.Join(media, "Nobody", "Demos", "01 Sketch.ogg"),
		testmedia.AudioOptions{Seconds: 1, Hz: 700})
	os.WriteFile(filepath.Join(media, "Nobody", "Demos", "cover.jpg"), tinyJPEG(t), 0o644)

	lib := owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Music", "kind": "music", "paths": []string{media}}, 201)["id"].(string)
	waitIdle(t, owner)

	libs := decodeList(t, owner, "/api/v1/libraries")
	counts := libs[0]["counts"].(map[string]any)
	if libs[0]["kind"] != "music" || counts["artists"] != 3.0 || counts["albums"] != 3.0 || counts["tracks"] != 4.0 {
		t.Fatalf("library: %v", libs[0])
	}
	var page itemPage
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/music/albums", &page)
	if page.Total != 3 || strings.Join(itemTitlesOf(page.Items), ",") != "Demos,Homogenic,OK Computer" {
		t.Fatalf("albums: %v", itemTitlesOf(page.Items))
	}
	albums := map[string]map[string]any{}
	for _, a := range page.Items {
		albums[a["title"].(string)] = a
		if a["posterId"] == nil || a["posterId"] == "" {
			t.Errorf("album %v has no cover", a["title"])
		}
	}
	if albums["OK Computer"]["showTitle"] != "Radiohead" || albums["OK Computer"]["episodeCount"] != 2.0 {
		t.Fatalf("album card: %v", albums["OK Computer"])
	}
	page = itemPage{} // decoding into the old page would write into the album maps
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/music/artists?sort=title", &page)
	if strings.Join(itemTitlesOf(page.Items), ",") != "Björk,Nobody,Radiohead" {
		t.Fatalf("artists: %v", itemTitlesOf(page.Items))
	}
	page = itemPage{}
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/music/tracks", &page)
	if page.Total != 4 {
		t.Fatalf("tracks: %v", page)
	}

	// Each cover opens: the Cover Art Archive's, the one in the file, the folder's.
	for _, name := range []string{"OK Computer", "Homogenic", "Demos"} {
		resp, body := getBody(t, owner, "/api/v1/images/"+albums[name]["posterId"].(string))
		if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "image/") || len(body) == 0 {
			t.Fatalf("cover of %s: %d %s", name, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
	}
	okID := albums["OK Computer"]["id"].(string)
	detail := owner.do("GET", "/api/v1/items/"+okID, nil, 200)
	if detail["kind"] != "album" || detail["artist"].(map[string]any)["title"] != "Radiohead" {
		t.Fatalf("album detail: %v", detail)
	}
	if ids, _ := detail["externalIds"].(map[string]any); ids["musicbrainz_group"] != "b1392450-e666-3926-a536-22c65f834433" {
		t.Fatalf("album not matched on MusicBrainz: %v", ids)
	}

	// The album's tracks in order, with what the player needs.
	tracks := decodeList(t, owner, "/api/v1/items/"+okID+"/tracks")
	if len(tracks) != 2 || tracks[0]["title"] != "Airbag" || tracks[1]["number"] != 2.0 || tracks[0]["codec"] != "flac" ||
		tracks[0]["albumTitle"] != "OK Computer" || tracks[0]["fileId"] == nil {
		t.Fatalf("tracks: %v", tracks)
	}
	airbag := tracks[0]
	resp, body := getBody(t, owner, "/api/v1/files/"+airbag["fileId"].(string)+"/stream")
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "audio/flac" || !strings.HasPrefix(string(body), "fLaC") {
		t.Fatalf("direct stream: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	resp, body = getBody(t, owner, "/api/v1/files/"+airbag["fileId"].(string)+"/audio?format=mp3&bitrate=128&startMs=500")
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "audio/mpeg" || len(body) < 1000 {
		t.Fatalf("converted: %d %s %d bytes", resp.StatusCode, resp.Header.Get("Content-Type"), len(body))
	}
	owner.do("GET", "/api/v1/files/"+airbag["fileId"].(string)+"/audio?format=wav", nil, 400)

	// Listening: a skipped song does not count, a finished one does.
	if r := owner.do("POST", "/api/v1/items/"+airbag["id"].(string)+"/listened", map[string]any{"positionMs": 300}, 200); r["playCount"] != 0.0 {
		t.Fatalf("skipped: %v", r)
	}
	if r := owner.do("POST", "/api/v1/items/"+airbag["id"].(string)+"/listened", map[string]any{"positionMs": 1900}, 200); r["playCount"] != 1.0 {
		t.Fatalf("listened: %v", r)
	}
	owner.do("POST", "/api/v1/items/"+okID+"/listened", map[string]any{"positionMs": 1900}, 422)
	owner.do("POST", "/api/v1/items/"+airbag["id"].(string)+"/favorite", map[string]any{"favorite": true}, 200)
	page = itemPage{}
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/music/tracks?favorites=true", &page)
	if page.Total != 1 {
		t.Fatalf("favourite tracks: %v", page)
	}

	// Playlists: an album adds its tracks; entries can repeat and be reordered.
	pl := owner.do("POST", "/api/v1/playlists", map[string]any{"name": " Mix ", "itemIds": []string{okID}}, 201)
	if pl["name"] != "Mix" || len(pl["tracks"].([]any)) != 2 {
		t.Fatalf("new playlist: %v", pl)
	}
	plID := pl["id"].(string)
	pl = owner.do("POST", "/api/v1/playlists/"+plID+"/entries", map[string]any{"itemIds": []string{airbag["id"].(string)}}, 200)
	entries := pl["tracks"].([]any)
	if len(entries) != 3 || pl["count"] != 3.0 {
		t.Fatalf("after adding: %v", pl)
	}
	ids := []string{}
	for i := len(entries) - 1; i >= 0; i-- {
		ids = append(ids, entries[i].(map[string]any)["entryId"].(string))
	}
	pl = owner.do("PUT", "/api/v1/playlists/"+plID+"/order", map[string]any{"entryIds": ids}, 200)
	if first := pl["tracks"].([]any)[0].(map[string]any); first["entryId"] != ids[0] {
		t.Fatalf("order: %v", pl["tracks"])
	}
	owner.do("PUT", "/api/v1/playlists/"+plID+"/order", map[string]any{"entryIds": ids[:2]}, 422)
	owner.do("DELETE", "/api/v1/playlists/"+plID+"/entries/"+ids[0], nil, 204)
	owner.do("PATCH", "/api/v1/playlists/"+plID, map[string]any{"name": ""}, 422)
	owner.do("PATCH", "/api/v1/playlists/"+plID, map[string]any{"name": "Road"}, 200)
	list := decodeList(t, owner, "/api/v1/playlists")
	if len(list) != 1 || list[0]["name"] != "Road" || list[0]["count"] != 2.0 || len(list[0]["posterIds"].([]any)) != 1 {
		t.Fatalf("playlists: %v", list)
	}
	if tr := decodeList(t, owner, "/api/v1/items/"+plID+"/tracks"); len(tr) != 2 {
		t.Fatalf("playlist as a track source: %v", tr)
	}

	// Someone else sees neither the playlist nor, without access, the music.
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "bob", "password": "bobs long passphrase",
		"allLibraries": false, "libraryIds": []string{}}, 201)
	bob := signIn(t, owner, "bob", "bobs long passphrase")
	bob.do("GET", "/api/v1/playlists/"+plID, nil, 404)
	bob.do("DELETE", "/api/v1/playlists/"+plID, nil, 404)
	bob.do("GET", "/api/v1/items/"+okID+"/tracks", nil, 404)
	bob.do("GET", "/api/v1/files/"+airbag["fileId"].(string)+"/audio", nil, 404)
	bp := bob.do("POST", "/api/v1/playlists", map[string]any{"name": "Mine", "itemIds": []string{okID, plID}}, 201)
	if len(bp["tracks"].([]any)) != 0 {
		t.Fatalf("bob added tracks he may not see: %v", bp)
	}
	owner.do("DELETE", "/api/v1/playlists/"+plID, nil, 204)
}

// tinyJPEG draws a small picture with FFmpeg.
func tinyJPEG(t *testing.T) []byte {
	t.Helper()
	out := filepath.Join(t.TempDir(), "c.jpg")
	if b, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "color=c=blue:size=32x32", "-frames:v", "1", out).CombinedOutput(); err != nil {
		t.Fatalf("cover: %v %s", err, b)
	}
	b, _ := os.ReadFile(out)
	return b
}
