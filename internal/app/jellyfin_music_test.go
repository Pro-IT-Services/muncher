package app

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"muncher/internal/testmedia"
)

// TestJellyfinMusic browses, plays and keeps playlists through the
// compatible API the way Finamp and Symfonium do.
func TestJellyfinMusic(t *testing.T) {
	testmedia.Require(t)
	t.Setenv("MUNCHER_JELLYFIN_LISTEN", "127.0.0.1:0")
	t.Setenv("MUNCHER_TMDB_KEY", "")
	t.Setenv("MUNCHER_MUSICBRAINZ_URL", "http://127.0.0.1:1/ws/2") // no internet in tests
	owner, _, stop := setUp(t)
	defer stop()
	base := "http://" + owner.do("GET", "/api/v1/admin/settings/jellyfin", nil, 200)["address"].(string)

	media := t.TempDir()
	tags := func(title, track string) map[string]string {
		return map[string]string{"artist": "Radiohead", "album_artist": "Radiohead", "album": "OK Computer", "date": "1997",
			"genre": "Alternative Rock", "title": title, "track": track}
	}
	testmedia.MakeAudio(t, filepath.Join(media, "Radiohead", "OK Computer", "01.flac"), testmedia.AudioOptions{Seconds: 2, Tags: tags("Airbag", "1")})
	testmedia.MakeAudio(t, filepath.Join(media, "Radiohead", "OK Computer", "02.flac"), testmedia.AudioOptions{Seconds: 2, Hz: 330, Tags: tags("Paranoid Android", "2")})
	testmedia.MakeAudio(t, filepath.Join(media, "Björk", "Homogenic", "01 Hunter.mp3"), testmedia.AudioOptions{Seconds: 1, Cover: true,
		Tags: map[string]string{"artist": "Björk; Guest", "album_artist": "Björk", "album": "Homogenic", "title": "Hunter", "genre": "Electronic"}})
	owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Music", "kind": "music", "paths": []string{media}}, 201)
	waitIdle(t, owner)

	app := &jfClient{t: t, base: base, app: "Finamp", device: "Phone", deviceID: "finamp-1"}
	auth := app.do("POST", "/Users/AuthenticateByName", map[string]any{"Username": "owner", "Pw": "a good long phrase"}, 200)
	app.token = auth["AccessToken"].(string)
	uid := auth["User"].(map[string]any)["Id"].(string)

	views := byName(app.list("/UserViews?userId=" + uid))
	music := views["Music"]
	if music == nil || music["CollectionType"] != "music" || views["Playlists"]["CollectionType"] != "playlists" {
		t.Fatalf("views: %v", views)
	}
	lib := music["Id"].(string)

	// Albums, artists and songs as Finamp's tabs ask for them.
	albums := byName(app.list("/Users/" + uid + "/Items?ParentId=" + lib + "&IncludeItemTypes=MusicAlbum&Recursive=true&SortBy=SortName&Fields=Genres"))
	okc := albums["OK Computer"]
	if len(albums) != 2 || okc["Type"] != "MusicAlbum" || okc["AlbumArtist"] != "Radiohead" || okc["ChildCount"] != 2.0 ||
		okc["ProductionYear"] != 1997.0 {
		t.Fatalf("albums: %v", albums)
	}
	artists := byName(app.list("/Artists/AlbumArtists?ParentId=" + lib + "&UserId=" + uid))
	if len(artists) != 2 || artists["Radiohead"]["Type"] != "MusicArtist" || artists["Radiohead"]["AlbumCount"] != 1.0 {
		t.Fatalf("artists: %v", artists)
	}
	byArtist := app.list("/Items?AlbumArtistIds=" + artists["Radiohead"]["Id"].(string) + "&IncludeItemTypes=MusicAlbum&Recursive=true")
	if len(byArtist) != 1 {
		t.Fatalf("albums by artist: %v", byArtist)
	}
	songs := app.list("/Items?ParentId=" + okc["Id"].(string) + "&SortBy=ParentIndexNumber,IndexNumber,SortName&Fields=MediaSources")
	if len(songs) != 2 {
		t.Fatalf("songs: %v", songs)
	}
	airbag := songs[0].(map[string]any)
	if airbag["Name"] != "Airbag" || airbag["Type"] != "Audio" || airbag["MediaType"] != "Audio" || airbag["Album"] != "OK Computer" ||
		airbag["AlbumId"] != okc["Id"] || airbag["IndexNumber"] != 1.0 || len(airbag["MediaSources"].([]any)) != 1 {
		t.Fatalf("song: %v", airbag)
	}
	hunter := byName(app.list("/Items?ParentId=" + lib + "&IncludeItemTypes=Audio&Recursive=true"))["Hunter"]
	if items, _ := hunter["ArtistItems"].([]any); len(items) != 2 || hunter["AlbumPrimaryImageTag"] == nil {
		t.Fatalf("song with a guest and a cover: %v", hunter)
	}
	// A song shows its album's cover.
	if resp, b := app.raw("GET", "/Items/"+hunter["Id"].(string)+"/Images/Primary", nil, nil); resp.StatusCode != 200 || len(b) == 0 {
		t.Fatalf("song cover: %d", resp.StatusCode)
	}
	if g := app.list("/MusicGenres?ParentId=" + lib); len(g) != 2 {
		t.Fatalf("genres: %v", g)
	}
	if hits := app.list("/Items?SearchTerm=paranoid&IncludeItemTypes=Audio&Recursive=true"); len(hits) != 1 {
		t.Fatalf("search: %v", hits)
	}
	if latest := app.list("/Users/" + uid + "/Items/Latest?ParentId=" + lib + "&IncludeItemTypes=Audio&Limit=10"); len(latest) != 2 {
		t.Fatalf("latest albums: %v", latest)
	}

	// Playing: as it is when the app takes FLAC, converted when it does not.
	id := airbag["Id"].(string)
	pi := app.do("POST", "/Items/"+id+"/PlaybackInfo?UserId="+uid, map[string]any{}, 200)
	src := pi["MediaSources"].([]any)[0].(map[string]any)
	if src["SupportsDirectPlay"] != true || src["Container"] != "flac" || !strings.Contains(src["TranscodingUrl"].(string), "stream.mp3") {
		t.Fatalf("playback info: %v", src)
	}
	resp, b := app.raw("GET", "/Audio/"+id+"/universal?UserId="+uid+"&Container=opus,mp3,flac&api_key="+app.token, nil, nil)
	if resp.StatusCode != 200 || !strings.HasPrefix(string(b), "fLaC") {
		t.Fatalf("universal, direct: %d %q", resp.StatusCode, b[:min(len(b), 8)])
	}
	resp, b = app.raw("GET", "/Audio/"+id+"/universal?Container=mp3&TranscodingContainer=mp3&AudioCodec=mp3&MaxStreamingBitrate=128000", nil, nil)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "audio/mpeg" || len(b) < 1000 {
		t.Fatalf("universal, converted: %d %s %d", resp.StatusCode, resp.Header.Get("Content-Type"), len(b))
	}
	resp, b = app.raw("GET", "/Audio/"+id+"/stream?static=true", map[string]any{}, map[string]string{"Range": "bytes=0-3"})
	if resp.StatusCode != 206 || string(b) != "fLaC" {
		t.Fatalf("stream, static: %d %q", resp.StatusCode, b)
	}
	app.do("POST", "/Sessions/Playing", map[string]any{"ItemId": id, "PlaySessionId": pi["PlaySessionId"], "PositionTicks": 0}, 204)
	app.do("POST", "/Sessions/Playing/Stopped", map[string]any{"ItemId": id, "PlaySessionId": pi["PlaySessionId"], "PositionTicks": 19_000_000}, 204)
	if ud := app.do("GET", "/Items/"+id, nil, 200)["UserData"].(map[string]any); ud["PlayCount"] != 1.0 {
		t.Fatalf("play count: %v", ud)
	}

	// Playlists: made with an album, listed, reordered, emptied, deleted.
	made := app.do("POST", "/Playlists?Name=Mix&Ids="+okc["Id"].(string)+"&UserId="+uid, map[string]any{}, 200)
	pl := made["Id"].(string)
	app.do("POST", "/Playlists/"+pl+"/Items?Ids="+hunter["Id"].(string), nil, 204)
	lists := byName(app.list("/Items?IncludeItemTypes=Playlist&Recursive=true"))
	if lists["Mix"]["Type"] != "Playlist" || lists["Mix"]["ChildCount"] != 3.0 {
		t.Fatalf("playlists: %v", lists)
	}
	if v := app.list("/Items?ParentId=" + views["Playlists"]["Id"].(string)); len(v) != 1 {
		t.Fatalf("playlists view: %v", v)
	}
	entries := app.list("/Playlists/" + pl + "/Items?UserId=" + uid)
	if len(entries) != 3 || entries[2].(map[string]any)["Name"] != "Hunter" {
		t.Fatalf("entries: %v", entries)
	}
	last := entries[2].(map[string]any)["PlaylistItemId"].(string)
	app.do("POST", "/Playlists/"+pl+"/Items/"+last+"/Move/0", nil, 204)
	entries = app.list("/Items?ParentId=" + pl)
	if entries[0].(map[string]any)["Name"] != "Hunter" {
		t.Fatalf("after moving: %v", entries)
	}
	app.do("DELETE", "/Playlists/"+pl+"/Items?EntryIds="+last, nil, 204)
	if entries = app.list("/Playlists/" + pl + "/Items"); len(entries) != 2 {
		t.Fatalf("after removing: %d", len(entries))
	}
	if mix := app.list("/Items/" + id + "/InstantMix?Limit=10"); len(mix) != 3 || mix[0].(map[string]any)["Id"] != id {
		t.Fatalf("instant mix: %v", mix)
	}
	app.do("DELETE", "/Items/"+id, nil, 403)
	app.do("DELETE", "/Items/"+pl, nil, 204)
	app.do("GET", "/Playlists/"+pl+"/Items", nil, 404)

	// The web app sees the play the music app reported.
	var tracks []map[string]any
	r2, body := getBody(t, owner, "/api/v1/items/"+okc["Id"].(string)[:8]+"-"+okc["Id"].(string)[8:12]+"-"+okc["Id"].(string)[12:16]+"-"+okc["Id"].(string)[16:20]+"-"+okc["Id"].(string)[20:]+"/tracks")
	if r2.StatusCode != 200 || json.Unmarshal(body, &tracks) != nil || tracks[0]["playCount"] != 1.0 {
		t.Fatalf("web tracks: %d %s", r2.StatusCode, body)
	}
}

// TestJellyfinBooks: books and audiobooks through the compatible API.
func TestJellyfinBooks(t *testing.T) {
	testmedia.Require(t)
	t.Setenv("MUNCHER_JELLYFIN_LISTEN", "127.0.0.1:0")
	t.Setenv("MUNCHER_TMDB_KEY", "")
	owner, _, stop := setUp(t)
	defer stop()
	base := "http://" + owner.do("GET", "/api/v1/admin/settings/jellyfin", nil, 200)["address"].(string)
	media := t.TempDir()
	tags := map[string]string{"album": "Project Hail Mary", "album_artist": "Andy Weir"}
	testmedia.MakeAudio(t, filepath.Join(media, "Andy Weir", "Project Hail Mary", "01.mp3"), testmedia.AudioOptions{Seconds: 2, Tags: tags})
	testmedia.MakeAudio(t, filepath.Join(media, "Andy Weir", "Project Hail Mary", "02.mp3"), testmedia.AudioOptions{Seconds: 2, Hz: 330, Tags: tags})
	testmedia.MakeAudio(t, filepath.Join(media, "Andy Weir", "The Martian.m4b"), testmedia.AudioOptions{Seconds: 3, Hz: 500,
		Tags: map[string]string{"album": "The Martian", "artist": "Andy Weir"}, Chapters: []string{"Sol 6", "Sol 7"}})
	zipFile(t, filepath.Join(media, "Ursula K. Le Guin", "Earthsea.epub"), [][2]string{
		{"META-INF/container.xml", `<container><rootfiles><rootfile full-path="b.opf"/></rootfiles></container>`},
		{"b.opf", `<package><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>A Wizard of Earthsea</dc:title>
<dc:creator>Ursula K. Le Guin</dc:creator></metadata><manifest><item id="a" href="a.xhtml" media-type="application/xhtml+xml"/></manifest>
<spine><itemref idref="a"/></spine></package>`}, {"a.xhtml", "<html/>"}})
	owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Books", "kind": "book", "paths": []string{media}}, 201)
	waitIdle(t, owner)

	app := &jfClient{t: t, base: base, app: "Jellyfin Web", device: "Browser", deviceID: "web-1"}
	auth := app.do("POST", "/Users/AuthenticateByName", map[string]any{"Username": "owner", "Pw": "a good long phrase"}, 200)
	app.token = auth["AccessToken"].(string)
	views := byName(app.list("/UserViews"))
	if views["Books"]["CollectionType"] != "books" {
		t.Fatalf("views: %v", views)
	}
	items := byName(app.list("/Items?ParentId=" + views["Books"]["Id"].(string) + "&Recursive=true&IncludeItemTypes=AudioBook,Book&Fields=People"))
	phm, ws := items["Project Hail Mary"], items["A Wizard of Earthsea"]
	if phm["Type"] != "AudioBook" || phm["MediaType"] != "Audio" || ws["Type"] != "Book" || ws["MediaType"] != "Book" || len(items) != 3 {
		t.Fatalf("books: %v", items)
	}
	// One part: as it is. Several parts: one converted stream as long as the book.
	martian := app.do("GET", "/Items/"+items["The Martian"]["Id"].(string), nil, 200)
	if chs, _ := martian["Chapters"].([]any); len(chs) != 2 {
		t.Fatalf("m4b chapters: %v", martian["Chapters"])
	}
	pi := app.do("POST", "/Items/"+phm["Id"].(string)+"/PlaybackInfo", map[string]any{}, 200)
	src := pi["MediaSources"].([]any)[0].(map[string]any)
	if src["SupportsDirectPlay"] != false || src["RunTimeTicks"].(float64) < 39_000_000 || src["TranscodingUrl"] == nil {
		t.Fatalf("multi-part playback info: %v", src)
	}
	resp, b := app.raw("GET", "/Audio/"+phm["Id"].(string)+"/universal?Container=mp3&TranscodingContainer=mp3&AudioCodec=mp3", nil, nil)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "audio/mpeg" || len(b) < 30_000 {
		t.Fatalf("joined stream: %d %s %d bytes", resp.StatusCode, resp.Header.Get("Content-Type"), len(b))
	}
	app.do("POST", "/Sessions/Playing/Progress", map[string]any{"ItemId": phm["Id"], "PositionTicks": 39_900_000}, 204)
	if ud := app.do("GET", "/Items/"+phm["Id"].(string), nil, 200)["UserData"].(map[string]any); ud["Played"] != true {
		t.Fatalf("audiobook position: %v", ud)
	}
	// Books download as they are.
	resp, b = app.raw("GET", "/Items/"+ws["Id"].(string)+"/Download", nil, nil)
	if resp.StatusCode != 200 || !strings.HasPrefix(string(b), "PK") {
		t.Fatalf("book download: %d", resp.StatusCode)
	}
}
