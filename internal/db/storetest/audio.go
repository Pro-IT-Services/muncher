package storetest

import (
	"errors"
	"testing"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// testAudio: ReplayGain and gapless details of an audio file are stored,
// replaced (also by fewer fields) and read back; a file never read has none.
func testAudio(t *testing.T, s db.Store) {
	c := ctx()
	lib := newLibrary(t, s, domain.LibraryMusic, "/music")
	artist := newItem(lib, domain.ItemArtist, "artist:a", "Artist", "", "")
	album := newItem(lib, domain.ItemAlbum, "album:a:b", "Album", artist.ID, artist.ID)
	song := newItem(lib, domain.ItemTrack, "track:1", "One", album.ID, artist.ID)
	for _, it := range []*domain.Item{artist, album, song} {
		must(t, s.Items().Insert(c, it))
	}
	_, f := addFile(t, s, lib, song, "/music/a/b/1.flac", "h1")

	if _, err := s.Audio().Get(c, f.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("a file never read: %v", err)
	}
	f64 := func(v float64) *float64 { return &v }
	delay, padding, samples := 1105, 460, int64(10_000_000_000) // beyond 32 bits
	must(t, s.Audio().Set(c, &domain.FileAudio{FileID: f.ID, TrackGain: f64(-6.48), TrackPeak: f64(0.988553),
		AlbumGain: f64(-7.1), AlbumPeak: f64(1), DelaySamples: &delay, PaddingSamples: &padding, Samples: &samples, HasLyrics: true}))
	got, err := s.Audio().Get(c, f.ID)
	must(t, err)
	if got.FileID != f.ID || got.TrackGain == nil || *got.TrackGain != -6.48 || *got.TrackPeak != 0.988553 || *got.AlbumGain != -7.1 ||
		*got.AlbumPeak != 1 || *got.DelaySamples != 1105 || *got.PaddingSamples != 460 || *got.Samples != samples || !got.HasLyrics || got.UpdatedAt.IsZero() {
		t.Fatalf("audio: %+v", got)
	}

	// Tags rewritten with fewer fields: the old values go.
	must(t, s.Audio().Set(c, &domain.FileAudio{FileID: f.ID, TrackGain: f64(2)}))
	got, err = s.Audio().Get(c, f.ID)
	must(t, err)
	if got.TrackGain == nil || *got.TrackGain != 2 || got.TrackPeak != nil || got.AlbumGain != nil || got.DelaySamples != nil || got.Samples != nil || got.HasLyrics {
		t.Fatalf("audio after a rewrite: %+v", got)
	}
	if _, err := s.Audio().Get(c, "not-an-id"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("a malformed id: %v", err)
	}

	// Sidecar flags, and the background fill-in: probed song files without
	// a row are listed, and filling in never replaces a row a scan wrote.
	song2 := newItem(lib, domain.ItemTrack, "track:2", "Two", album.ID, artist.ID)
	must(t, s.Items().Insert(c, song2))
	_, f2 := addFile(t, s, lib, song2, "/music/a/b/2.flac", "h2")
	if rows, err := s.Audio().WithoutRow(c, 10); err != nil || len(rows) != 0 {
		t.Fatalf("an unprobed file listed: %v %v", rows, err)
	}
	now := db.Now()
	f2.ProbedAt, f2.Probe = &now, `{"format":{"tags":{}}}`
	must(t, s.Media().UpdateFileProbe(c, f2))
	rows, err := s.Audio().WithoutRow(c, 10)
	must(t, err)
	if len(rows) != 1 || rows[0].ID != f2.ID || rows[0].Probe == "" {
		t.Fatalf("files without a row: %d", len(rows))
	}
	must(t, s.Audio().SetSidecar(c, f2.ID, true)) // no row: nothing to update, no error
	if _, err := s.Audio().Get(c, f2.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("SetSidecar made a row: %v", err)
	}
	must(t, s.Audio().Set(c, &domain.FileAudio{FileID: f2.ID, TrackGain: f64(1)})) // a scan writes first
	must(t, s.Audio().SetIfMissing(c, &domain.FileAudio{FileID: f2.ID, TrackGain: f64(9), HasLyrics: true}))
	got, err = s.Audio().Get(c, f2.ID)
	must(t, err)
	if *got.TrackGain != 1 || got.HasLyrics {
		t.Fatalf("the fill-in replaced a scan's row: %+v", got)
	}
	if rows, err = s.Audio().WithoutRow(c, 10); err != nil || len(rows) != 0 {
		t.Fatalf("a file with a row listed: %v %v", rows, err)
	}
	must(t, s.Audio().SetSidecar(c, f2.ID, true))
	side, err := s.Audio().Sidecars(c, lib.ID)
	must(t, err)
	if len(side) != 2 || !side[f2.ID] || side[f.ID] {
		t.Fatalf("sidecars: %v", side)
	}
	must(t, s.Audio().SetIfMissing(c, &domain.FileAudio{FileID: f2.ID, SidecarLyrics: false})) // still a no-op
	if side, _ = s.Audio().Sidecars(c, lib.ID); !side[f2.ID] {
		t.Fatal("SetIfMissing changed the sidecar flag")
	}
	if side, err = s.Audio().Sidecars(c, "not-an-id"); err != nil || len(side) != 0 {
		t.Fatalf("sidecars of a malformed id: %v %v", side, err)
	}
}
