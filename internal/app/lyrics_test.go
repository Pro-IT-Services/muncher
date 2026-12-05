package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"muncher/internal/testmedia"
)

// TestLyricsAndGain: ReplayGain read from tags at scan, lyrics from .lrc and
// .txt files beside songs and from tags, through the web API and the
// Jellyfin-compatible one, and who may see them.
func TestLyricsAndGain(t *testing.T) {
	testmedia.Require(t)
	t.Setenv("MUNCHER_JELLYFIN_LISTEN", "127.0.0.1:0")
	t.Setenv("MUNCHER_TMDB_KEY", "")
	t.Setenv("MUNCHER_MUSICBRAINZ_URL", "http://127.0.0.1:1/ws/2") // no internet in tests
	owner, _, stop := setUp(t)
	defer stop()
	base := "http://" + owner.do("GET", "/api/v1/admin/settings/jellyfin", nil, 200)["address"].(string)

	media, outside := t.TempDir(), t.TempDir()
	dir := filepath.Join(media, "Band", "Album")
	tags := func(title string, kv ...string) map[string]string {
		m := map[string]string{"artist": "Band", "album_artist": "Band", "album": "Album", "title": title}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	testmedia.MakeAudio(t, filepath.Join(dir, "01 Synced.flac"), testmedia.AudioOptions{Seconds: 2, Tags: tags("Synced", "track", "1",
		"REPLAYGAIN_TRACK_GAIN", "-6.48 dB", "REPLAYGAIN_TRACK_PEAK", "0.900000",
		"REPLAYGAIN_ALBUM_GAIN", "-7.10 dB", "REPLAYGAIN_ALBUM_PEAK", "1.000000", "LYRICS", "embedded words\nare shadowed")})
	write("01 Synced.lrc", "\xef\xbb\xbf[ti:Synced]\r\n[ar:Band]\r\n[00:12.00]First <00:12.50>line\r\n[00:20.50][01:00.00]Chorus\r\n[00:30.00]\r\n")
	testmedia.MakeAudio(t, filepath.Join(dir, "02 Embedded.flac"), testmedia.AudioOptions{Hz: 330, Tags: tags("Embedded", "track", "2",
		"UNSYNCEDLYRICS", "Line one\nLine two\n\n<b>Verse</b> two")})
	testmedia.MakeAudio(t, filepath.Join(dir, "03 Text.mp3"), testmedia.AudioOptions{Hz: 440, Tags: tags("Text", "track", "3")})
	write("03 Text.txt", "Un caf\xe9 noir\nd\xe9j\xe0 vu")
	testmedia.MakeAudio(t, filepath.Join(dir, "04 Opus.opus"), testmedia.AudioOptions{Seconds: 1, Hz: 550, Tags: tags("Opus", "track", "4",
		"R128_TRACK_GAIN", "-1280", "R128_ALBUM_GAIN", "256")})
	testmedia.MakeAudio(t, filepath.Join(dir, "05 None.mp3"), testmedia.AudioOptions{Hz: 660, Tags: tags("None", "track", "5")})
	testmedia.MakeAudio(t, filepath.Join(dir, "06 Big.mp3"), testmedia.AudioOptions{Hz: 770, Tags: tags("Big", "track", "6")})
	write("06 Big.txt", strings.Repeat("a long line of lyrics that goes on and on\n", 40000)) // 1.6 MB
	testmedia.MakeAudio(t, filepath.Join(dir, "07 Escape.mp3"), testmedia.AudioOptions{Hz: 880, Tags: tags("Escape", "track", "7")})
	if err := os.WriteFile(filepath.Join(outside, "secret.lrc"), []byte("[00:01.00]outside the library"), 0o644); err != nil {
		t.Fatal(err)
	}
	linked := os.Symlink(filepath.Join(outside, "secret.lrc"), filepath.Join(dir, "07 Escape.lrc")) == nil
	testmedia.MakeAudio(t, filepath.Join(dir, "08 Dir.mp3"), testmedia.AudioOptions{Hz: 990, Tags: tags("Dir", "track", "8")})
	if err := os.Mkdir(filepath.Join(dir, "08 Dir.lrc"), 0o755); err != nil { // a folder is no lyrics file
		t.Fatal(err)
	}

	lib := owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Music", "kind": "music", "paths": []string{media}}, 201)["id"].(string)
	waitIdle(t, owner)
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "bob", "password": "bobs long passphrase",
		"allLibraries": false, "libraryIds": []string{}}, 201)
	bob := signIn(t, owner, "bob", "bobs long passphrase")

	var page itemPage
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/music/tracks", &page)
	if page.Total != 8 {
		t.Fatalf("tracks: %d", page.Total)
	}
	ids := map[string]string{}
	for _, it := range page.Items {
		ids[it["title"].(string)] = it["id"].(string)
	}
	var albums itemPage
	getJSON(t, owner, "/api/v1/libraries/"+lib+"/music/albums", &albums)
	if len(albums.Items) != 1 {
		t.Fatalf("albums: %v", albums.Items)
	}
	albumID := albums.Items[0]["id"].(string)

	// ReplayGain: from FLAC and Vorbis comments, from Opus's R128 tags (+5 dB
	// for the other reference level), and none where the file has none.
	byTitle := map[string]map[string]any{}
	for _, tr := range decodeList(t, owner, "/api/v1/items/"+albumID+"/tracks") {
		byTitle[tr["title"].(string)] = tr
	}
	rg := func(title string) map[string]any {
		m, _ := byTitle[title]["replayGain"].(map[string]any)
		return m
	}
	if g := rg("Synced"); g["trackGain"] != -6.48 || g["trackPeak"] != 0.9 || g["albumGain"] != -7.1 || g["albumPeak"] != 1.0 {
		t.Fatalf("flac gain: %v", g)
	}
	if g := rg("Opus"); g["trackGain"] != 0.0 || g["albumGain"] != 6.0 || g["trackPeak"] != nil {
		t.Fatalf("opus gain: %v", g)
	}
	if g := rg("None"); g != nil {
		t.Fatalf("a song without tags has gain: %v", g)
	}

	// Lyrics through the web API.
	lyrics := func(c *client, title string, want int) map[string]any {
		t.Helper()
		return c.do("GET", "/api/v1/items/"+ids[title]+"/lyrics", nil, want)
	}
	l := lyrics(owner, "Synced", 200) // the synced file beats the embedded text
	lines := l["lines"].([]any)
	if l["source"] != "lrc" || l["synced"] != true || l["title"] != "Synced" || l["artist"] != "Band" || len(lines) != 4 {
		t.Fatalf("synced lyrics: %v", l)
	}
	if first := lines[0].(map[string]any); first["startMs"] != 12000.0 || first["text"] != "First line" {
		t.Fatalf("first line: %v", first)
	}
	if last := lines[3].(map[string]any); last["startMs"] != 60000.0 || last["text"] != "Chorus" {
		t.Fatalf("a line with two stamps: %v", lines)
	}
	l = lyrics(owner, "Embedded", 200)
	lines = l["lines"].([]any)
	if l["source"] != "embedded" || l["synced"] != false || len(lines) != 4 || lines[3].(map[string]any)["text"] != "<b>Verse</b> two" ||
		lines[0].(map[string]any)["startMs"] != nil {
		t.Fatalf("embedded lyrics (markup stays text): %v", l)
	}
	l = lyrics(owner, "Text", 200)
	if lines = l["lines"].([]any); l["source"] != "txt" || len(lines) != 2 || lines[0].(map[string]any)["text"] != "Un café noir" {
		t.Fatalf("a Windows-1252 .txt: %v", l)
	}
	lyrics(owner, "None", 404)
	lyrics(owner, "Dir", 404)
	if linked {
		lyrics(owner, "Escape", 404) // a link leading out of the library is not followed
	}
	big := lyrics(owner, "Big", 200)
	if n := len(big["lines"].([]any)); n < 1000 || n > 512<<10/40 {
		t.Fatalf("a huge .txt was read in full or not at all: %d lines", n)
	}
	// A file dropped next to a song shows without a rescan.
	write("05 None.lrc", "[00:01.00]late arrival")
	if l = lyrics(owner, "None", 200); l["source"] != "lrc" {
		t.Fatalf("a new sidecar: %v", l)
	}
	owner.do("GET", "/api/v1/items/00000000-0000-0000-0000-000000000000/lyrics", nil, 404)
	owner.do("GET", "/api/v1/items/"+albumID+"/lyrics", nil, 404) // an album has none

	// Nobody without access to the library sees lyrics or loudness.
	for _, title := range []string{"Synced", "Embedded", "Text"} {
		lyrics(bob, title, 404)
	}
	bob.do("GET", "/api/v1/items/"+albumID+"/tracks", nil, 404)

	// Converted streams take a gain only as a sane number.
	fileID := byTitle["Synced"]["fileId"].(string)
	for _, bad := range []string{"abc", "99", "-99", "NaN", "Inf", "1e400"} {
		owner.do("GET", "/api/v1/files/"+fileID+"/audio?format=mp3&gainDb="+bad, nil, 400)
	}
	for _, g := range []string{"-6.5", "4"} {
		resp, body := getBody(t, owner, "/api/v1/files/"+fileID+"/audio?format=mp3&gainDb="+g)
		if resp.StatusCode != 200 || len(body) < 1000 {
			t.Fatalf("converted with %s dB: %d, %d bytes", g, resp.StatusCode, len(body))
		}
	}

	// The Jellyfin-compatible API: NormalizationGain, HasLyrics, /Audio/{id}/Lyrics.
	app := &jfClient{t: t, base: base, app: "Finamp", device: "Phone", deviceID: "finamp-1"}
	auth := app.ownerSignIn(owner)
	uid := auth["User"].(map[string]any)["Id"].(string)
	songs := byName(app.list("/Items?ParentId=" + jfParent(t, app, uid, "Album") + "&SortBy=IndexNumber"))
	if len(songs) != 8 {
		t.Fatalf("songs: %d", len(songs))
	}
	if songs["Synced"]["NormalizationGain"] != -6.48 || songs["Opus"]["NormalizationGain"] != 0.0 || songs["None"]["NormalizationGain"] != nil {
		t.Fatalf("NormalizationGain: %v %v %v", songs["Synced"]["NormalizationGain"], songs["Opus"]["NormalizationGain"], songs["None"]["NormalizationGain"])
	}
	if songs["Synced"]["HasLyrics"] != true || songs["Embedded"]["HasLyrics"] != true || songs["Text"]["HasLyrics"] != true || songs["Opus"]["HasLyrics"] != nil {
		t.Fatalf("HasLyrics: %v", songs)
	}
	dto := app.do("GET", "/Audio/"+songs["Synced"]["Id"].(string)+"/Lyrics", nil, 200)
	meta, jl := dto["Metadata"].(map[string]any), dto["Lyrics"].([]any)
	if meta["IsSynced"] != true || meta["Title"] != "Synced" || meta["Artist"] != "Band" || len(jl) != 4 {
		t.Fatalf("LyricDto: %v", dto)
	}
	if l0 := jl[0].(map[string]any); l0["Text"] != "First line" || l0["Start"] != 120000000.0 { // 12 s in ticks
		t.Fatalf("first lyric: %v", l0)
	}
	plain := app.do("GET", "/Audio/"+songs["Embedded"]["Id"].(string)+"/Lyrics", nil, 200)
	if plain["Metadata"].(map[string]any)["IsSynced"] != false || plain["Lyrics"].([]any)[0].(map[string]any)["Start"] != nil {
		t.Fatalf("plain LyricDto: %v", plain)
	}
	app.do("GET", "/Audio/"+songs["Opus"]["Id"].(string)+"/Lyrics", nil, 404)
	app.do("GET", "/Audio/"+songs["Synced"]["Id"].(string)+"/universal?Container=mp3&TranscodingContainer=mp3", nil, 200) // streaming is unchanged

	other := &jfClient{t: t, base: base, app: "Finamp", device: "Phone", deviceID: "finamp-2"}
	other.token = other.do("POST", "/Users/AuthenticateByName", map[string]any{"Username": "bob", "Pw": "bobs long passphrase"}, 200)["AccessToken"].(string)
	other.do("GET", "/Audio/"+songs["Synced"]["Id"].(string)+"/Lyrics", nil, 404)
}

// jfParent finds an album by name for the music app.
func jfParent(t *testing.T, app *jfClient, uid, name string) string {
	t.Helper()
	albums := byName(app.list("/Items?IncludeItemTypes=MusicAlbum&Recursive=true"))
	if albums[name] == nil {
		t.Fatalf("no album %q: %v", name, albums)
	}
	return albums[name]["Id"].(string)
}
