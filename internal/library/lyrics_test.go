package library

import (
	"os"
	"path/filepath"
	"testing"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/music"
	"muncher/internal/probe"
	"muncher/internal/testmedia"
)

// fileOf finds the audio file of the track with this title.
func (e *env) fileOf(title string) *domain.MediaFile {
	e.t.Helper()
	for _, it := range e.query(domain.ItemQuery{LibraryIDs: []string{e.lib.ID}, Kinds: []domain.ItemKind{domain.ItemTrack}}) {
		if it.Title != title {
			continue
		}
		vs, err := e.store.Media().ListVersions(bg, it.ID)
		if err != nil || len(vs) == 0 {
			e.t.Fatalf("versions of %s: %v", title, err)
		}
		files, err := e.store.Media().ListFilesByVersion(bg, vs[0].ID)
		if err != nil || len(files) == 0 {
			e.t.Fatalf("files of %s: %v", title, err)
		}
		return files[0]
	}
	e.t.Fatalf("no track %q", title)
	return nil
}

// TestScanReadsGainAndLyrics: tags are read at scan into file_audio, and
// lyrics are found beside songs and in tags.
func TestScanReadsGainAndLyrics(t *testing.T) {
	testmedia.Require(t)
	e := newEnv(t, domain.LibraryMusic)
	path, err := probe.Find("")
	if err != nil {
		t.Fatal(err)
	}
	e.sc.Prober = probe.New(path)
	tags := func(title string, kv ...string) map[string]string {
		m := map[string]string{"artist": "A", "album_artist": "A", "album": "B", "title": title}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	mk := func(name string, o testmedia.AudioOptions) {
		testmedia.MakeAudio(t, filepath.Join(e.root, "A", "B", name), o)
	}
	mk("1.flac", testmedia.AudioOptions{Tags: tags("Tagged", "REPLAYGAIN_TRACK_GAIN", "-3.5 dB", "REPLAYGAIN_TRACK_PEAK", "0.8",
		"iTunSMPB", " 00000000 00000840 000001CC 00000000009A8DB4 00000000", "LYRICS", "in the tags")})
	mk("2.mp3", testmedia.AudioOptions{Hz: 500, Tags: tags("Plain")})
	mk("3.flac", testmedia.AudioOptions{Hz: 600, Tags: tags("Fifo")})
	e.write("A/B/2.lrc", "[00:01.00]sidecar")
	if r := e.scan(); r.Added != 3 || r.ProbeErrors != 0 {
		t.Fatalf("scan: %+v", r)
	}

	a, err := e.store.Audio().Get(bg, e.fileOf("Tagged").ID)
	if err != nil {
		t.Fatal(err)
	}
	if a.TrackGain == nil || *a.TrackGain != -3.5 || *a.TrackPeak != 0.8 || a.AlbumGain != nil || !a.HasLyrics ||
		a.DelaySamples == nil || *a.DelaySamples != 0x840 || *a.PaddingSamples != 0x1cc || *a.Samples != 0x9a8db4 {
		t.Fatalf("audio of a tagged file: %+v", a)
	}
	// A file without tags still has a row: it was read.
	if a, err = e.store.Audio().Get(bg, e.fileOf("Plain").ID); err != nil || a.TrackGain != nil || a.HasLyrics || a.Samples != nil {
		t.Fatalf("audio of a plain file: %+v %v", a, err)
	}

	l, src, err := LoadLyrics(bg, e.store, e.fileOf("Tagged"))
	if err != nil || src != LyricsEmbedded || l.Synced || len(l.Lines) != 1 || l.Lines[0].Text != "in the tags" {
		t.Fatalf("embedded: %+v %q %v", l, src, err)
	}
	l, src, err = LoadLyrics(bg, e.store, e.fileOf("Plain"))
	if err != nil || src != LyricsLRC || !l.Synced || l.Lines[0].StartMs != 1000 {
		t.Fatalf("sidecar: %+v %q %v", l, src, err)
	}
	// The scan saw the lyrics file beside one song; a file added later is seen by the next scan.
	side := func(title string) bool {
		a, err := e.store.Audio().Get(bg, e.fileOf(title).ID)
		if err != nil {
			t.Fatal(err)
		}
		return a.SidecarLyrics
	}
	if !side("Plain") || side("Tagged") {
		t.Fatal("sidecar flags after the first scan")
	}
	// A synced sidecar beats plain tags; plain text beats nothing.
	e.write("A/B/1.lrc", "[00:02.00]synced wins")
	e.write("A/B/1.TXT", "") // case does not matter for the flag
	e.scan()
	if !side("Tagged") || !side("Plain") {
		t.Fatal("sidecar flags after a rescan")
	}
	if _, src, _ = LoadLyrics(bg, e.store, e.fileOf("Tagged")); src != LyricsLRC {
		t.Fatalf("synced sidecar over plain tags: %q", src)
	}
	// A missing file has no lyrics.
	gone := *e.fileOf("Plain")
	now := db.Now()
	gone.MissingSince = &now
	if _, _, err := LoadLyrics(bg, e.store, &gone); err != db.ErrNotFound {
		t.Fatalf("missing file: %v", err)
	}
	// A sidecar that is no regular file (a folder) is ignored.
	if err := os.Mkdir(filepath.Join(e.root, "A", "B", "3.lrc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadLyrics(bg, e.store, e.fileOf("Fifo")); err != db.ErrNotFound {
		t.Fatalf("a folder as sidecar: %v", err)
	}
}

// TestBackfillAudio: song files probed before audio details were kept get
// their row from the stored probe, once, without replacing a scan's row.
func TestBackfillAudio(t *testing.T) {
	e := newEnv(t, domain.LibraryMusic)
	now := db.Now()
	mk := func(name, probeJSON string, probeErr string) *domain.MediaFile {
		artist := &domain.Item{ID: db.NewID(), LibraryID: e.lib.ID, Kind: domain.ItemArtist, GroupKey: "artist:" + name, Title: name, SortTitle: name, AddedAt: now, UpdatedAt: now}
		track := &domain.Item{ID: db.NewID(), LibraryID: e.lib.ID, Kind: domain.ItemTrack, GroupKey: "track:" + name, Title: name, SortTitle: name, AddedAt: now, UpdatedAt: now}
		for _, it := range []*domain.Item{artist, track} {
			if err := e.store.Items().Insert(bg, it); err != nil {
				t.Fatal(err)
			}
		}
		v := &domain.Version{ID: db.NewID(), ItemID: track.ID, VersionKey: name, CreatedAt: now}
		if err := e.store.Media().InsertVersion(bg, v); err != nil {
			t.Fatal(err)
		}
		f := &domain.MediaFile{ID: db.NewID(), VersionID: v.ID, LibraryID: e.lib.ID, PartIndex: 1, Path: "/m/" + name + ".flac", Size: 1,
			Mtime: now, ContentHash: name, CreatedAt: now, UpdatedAt: now}
		if err := e.store.Media().InsertFile(bg, f); err != nil {
			t.Fatal(err)
		}
		f.ProbedAt, f.Probe, f.ProbeError = &now, probeJSON, probeErr
		if err := e.store.Media().UpdateFileProbe(bg, f); err != nil {
			t.Fatal(err)
		}
		return f
	}
	tagged := mk("tagged", `{"format":{"format_name":"flac","tags":{"REPLAYGAIN_TRACK_GAIN":"-2.5 dB","LYRICS":"words"}}}`, "")
	broken := mk("broken", `{}`, "ffprobe failed")
	scanned := mk("scanned", `{"format":{"tags":{"REPLAYGAIN_TRACK_GAIN":"-9 dB"}}}`, "")
	g := -1.0
	if err := e.store.Audio().Set(bg, &domain.FileAudio{FileID: scanned.ID, TrackGain: &g, SidecarLyrics: true}); err != nil {
		t.Fatal(err)
	}
	n, err := BackfillAudio(bg, e.store)
	if err != nil || n != 2 {
		t.Fatalf("backfill: %d %v", n, err)
	}
	a, err := e.store.Audio().Get(bg, tagged.ID)
	if err != nil || a.TrackGain == nil || *a.TrackGain != -2.5 || !a.HasLyrics || a.SidecarLyrics {
		t.Fatalf("tagged: %+v %v", a, err)
	}
	if a, err = e.store.Audio().Get(bg, broken.ID); err != nil || a.TrackGain != nil {
		t.Fatalf("a failed probe gets an empty row: %+v %v", a, err)
	}
	if a, _ = e.store.Audio().Get(bg, scanned.ID); *a.TrackGain != -1 || !a.SidecarLyrics {
		t.Fatalf("the scan's row was replaced: %+v", a)
	}
	if n, err = BackfillAudio(bg, e.store); err != nil || n != 0 {
		t.Fatalf("second run: %d %v", n, err)
	}
}

// TestFileAudioOf: loudness from the tags probe results hold.
func TestFileAudioOf(t *testing.T) {
	a := FileAudioOf("f", map[string]string{"R128_TRACK_GAIN": "0"}, true, db.Now())
	if a.TrackGain == nil || *a.TrackGain != 5 || a.HasLyrics || a.Samples != nil || !a.SidecarLyrics {
		t.Fatalf("%+v", a)
	}
	if got := music.EmbeddedLyrics(map[string]string{"lyrics-eng": "x"}); got != "x" {
		t.Fatal(got)
	}
}
