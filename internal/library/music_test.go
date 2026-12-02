package library

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"muncher/internal/domain"
	"muncher/internal/probe"
	"muncher/internal/testmedia"
)

func (e *env) query(q domain.ItemQuery) []*domain.Item {
	e.t.Helper()
	q.UserID = e.user.ID
	ids, _, err := e.store.Items().Query(bg, q)
	if err != nil {
		e.t.Fatal(err)
	}
	out := make([]*domain.Item, 0, len(ids))
	for _, id := range ids {
		it, err := e.store.Items().Get(bg, id)
		if err != nil {
			e.t.Fatal(err)
		}
		out = append(out, it)
	}
	return out
}

func itemTitles(items []*domain.Item) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it.Title)
	}
	return out
}

func TestMusicLibraryScan(t *testing.T) {
	testmedia.Require(t)
	e := newEnv(t, domain.LibraryMusic)
	path, err := probe.Find("")
	if err != nil {
		t.Fatal(err)
	}
	e.sc.Prober = probe.New(path)
	mk := func(rel string, o testmedia.AudioOptions) string {
		p := filepath.Join(e.root, filepath.FromSlash(rel))
		testmedia.MakeAudio(t, p, o)
		return p
	}
	ok := map[string]string{"artist": "Radiohead", "album_artist": "Radiohead", "album": "OK Computer", "date": "1997",
		"genre": "Alternative Rock", "MUSICBRAINZ_ALBUMID": "0b6b4ba0-d36f-47bd-b4ea-6a5b91842d29"}
	with := func(m map[string]string, kv ...string) map[string]string {
		out := map[string]string{}
		for k, v := range m {
			out[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			out[kv[i]] = kv[i+1]
		}
		return out
	}
	mk("Radiohead/OK Computer/01 Airbag.mp3", testmedia.AudioOptions{Seconds: 1, Cover: true, Tags: with(ok, "title", "Airbag", "track", "1/12")})
	mk("Radiohead/OK Computer/02 Paranoid Android.flac", testmedia.AudioOptions{Seconds: 2, Hz: 330, Tags: with(ok, "title", "Paranoid Android", "track", "2/12")})
	mk("Björk/Homogenic (1997)/01 Hunter.mp3", testmedia.AudioOptions{Hz: 550}) // no tags: folders say
	comp := map[string]string{"album": "Now 1", "compilation": "1"}
	mk("Compilations/Now 1/01.m4a", testmedia.AudioOptions{Hz: 600, Tags: with(comp, "artist", "Alpha", "title", "First", "track", "1")})
	mk("Compilations/Now 1/02.m4a", testmedia.AudioOptions{Hz: 660, Tags: with(comp, "artist", "Beta; Gamma", "title", "Second", "track", "2")})
	os.WriteFile(filepath.Join(e.root, "Radiohead", "OK Computer", "cover.jpg"), []byte("not audio"), 0o644)

	r := e.scan()
	if r.Found != 5 || r.Added != 5 || r.Probed != 5 || r.ProbeErrors != 0 {
		t.Fatalf("scan: %+v", r)
	}
	artists := e.query(domain.ItemQuery{LibraryIDs: []string{e.lib.ID}, Kinds: []domain.ItemKind{domain.ItemArtist}})
	if got := itemTitles(artists); !reflect.DeepEqual(got, []string{"Björk", "Radiohead", "Various Artists"}) {
		t.Fatalf("artists: %v", got)
	}
	radiohead := artists[1]
	albums := e.query(domain.ItemQuery{ParentID: radiohead.ID})
	if len(albums) != 1 || albums[0].Title != "OK Computer" || albums[0].Year == nil || *albums[0].Year != 1997 {
		t.Fatalf("albums: %v", itemTitles(albums))
	}
	album := albums[0]
	tracks := e.query(domain.ItemQuery{ParentID: album.ID, Sort: domain.QuerySortIndex})
	if got := itemTitles(tracks); !reflect.DeepEqual(got, []string{"Airbag", "Paranoid Android"}) {
		t.Fatalf("tracks: %v", got)
	}
	if tracks[0].Kind != domain.ItemTrack || tracks[0].ShowID != radiohead.ID || *tracks[0].IndexNumber != 1 {
		t.Fatalf("track: %+v", tracks[0])
	}
	if album.RuntimeMs == nil || *album.RuntimeMs < 2900 || *album.RuntimeMs > 3200 {
		t.Fatalf("album runtime: %d", *album.RuntimeMs)
	}
	ids, _ := e.store.Metadata().ExternalIDs(bg, album.ID)
	if ids[domain.ProviderMusicBrainzAlbum] != "0b6b4ba0-d36f-47bd-b4ea-6a5b91842d29" {
		t.Fatalf("album ids: %v", ids)
	}
	tags, _ := e.store.Metadata().ItemTags(bg, album.ID)
	if len(tags) != 1 || tags[0].Name != "Alternative Rock" {
		t.Fatalf("album genres: %+v", tags)
	}
	streams, _ := e.store.Media().ListStreams(bg, e.files(e.versions(tracks[0].ID)[0].ID)[0].ID)
	kinds := map[string]bool{}
	for _, s := range streams {
		kinds[s.Kind] = true
	}
	if !kinds["audio"] || !kinds["attachment"] || kinds["video"] {
		t.Fatalf("streams of a track with cover art: %v", kinds)
	}

	// Untagged: the folders give artist, album and year.
	bjork := e.query(domain.ItemQuery{ParentID: artists[0].ID})
	if len(bjork) != 1 || bjork[0].Title != "Homogenic" || *bjork[0].Year != 1997 {
		t.Fatalf("untagged album: %+v", bjork)
	}
	// A compilation is one album under Various Artists; each track keeps its artists.
	now := e.query(domain.ItemQuery{ParentID: artists[2].ID})
	if len(now) != 1 {
		t.Fatalf("compilation albums: %v", itemTitles(now))
	}
	nowTracks := e.query(domain.ItemQuery{ParentID: now[0].ID, Sort: domain.QuerySortIndex})
	if len(nowTracks) != 2 || !reflect.DeepEqual(TrackArtists(nowTracks[1]), []string{"Beta", "Gamma"}) {
		t.Fatalf("compilation tracks: %v %v", itemTitles(nowTracks), TrackArtists(nowTracks[1]))
	}

	// Retagging a file files it anew; the listening state goes with it.
	if d, err := Listened(bg, e.store, e.user.ID, tracks[0].ID, 600, 1000); err != nil || d.PlayCount != 1 {
		t.Fatalf("listened: %+v %v", d, err)
	}
	if d, _ := Listened(bg, e.store, e.user.ID, tracks[0].ID, 100, 1000); d.PlayCount != 1 {
		t.Fatalf("a skipped song counted: %+v", d)
	}
	mk("Radiohead/OK Computer/01 Airbag.mp3", testmedia.AudioOptions{Seconds: 1, Tags: with(ok, "title", "Airbag (Remastered)", "track", "1/12")})
	if r = e.scan(); r.Changed != 1 {
		t.Fatalf("rescan after retag: %+v", r)
	}
	tracks = e.query(domain.ItemQuery{ParentID: album.ID, Sort: domain.QuerySortIndex})
	if got := itemTitles(tracks); !reflect.DeepEqual(got, []string{"Airbag (Remastered)", "Paranoid Android"}) {
		t.Fatalf("tracks after retag: %v", got)
	}
	if d, err := e.store.UserData().Get(bg, e.user.ID, tracks[0].ID); err != nil || d.PlayCount != 1 {
		t.Fatalf("listening state lost on retag: %+v %v", d, err)
	}

	// Moving an album keeps its tracks; removing a file marks it missing.
	e.move("Björk/Homogenic (1997)/01 Hunter.mp3", "B/Björk - Homogenic (1997)/01 Hunter.mp3")
	if r = e.scan(); r.Moved != 1 || r.Missing != 1 {
		t.Fatalf("rescan after move: %+v", r)
	}
	os.Remove(filepath.Join(e.root, "Compilations", "Now 1", "01.m4a"))
	e.scan()
	if got := e.query(domain.ItemQuery{ParentID: now[0].ID}); len(got) != 1 {
		t.Fatalf("tracks after removing one: %v", itemTitles(got))
	}
}
