package playback

import (
	"context"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite"
	"muncher/internal/domain"
	"muncher/internal/playback/hls"
)

func TestInWindow(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 12, 3, h, m, 0, 0, time.Local) }
	for _, c := range []struct {
		from, to string
		now      time.Time
		want     bool
	}{
		{"", "", at(14, 0), true},
		{"01:00", "01:00", at(14, 0), true},
		{"01:00", "07:00", at(3, 30), true},
		{"01:00", "07:00", at(7, 0), false},
		{"23:00", "06:00", at(23, 30), true},
		{"23:00", "06:00", at(5, 59), true},
		{"23:00", "06:00", at(12, 0), false},
	} {
		if got := inWindow(c.from, c.to, c.now); got != c.want {
			t.Errorf("%s–%s at %s: %v", c.from, c.to, c.now.Format("15:04"), got)
		}
	}
	if (SegmentSettings{WhileWatching: "pause", From: "25:00"}).Validate() == nil {
		t.Fatal("25:00 accepted")
	}
	if (SegmentSettings{WhileWatching: "never"}).Validate() == nil {
		t.Fatal("unknown mode accepted")
	}
}

func TestActivity(t *testing.T) {
	now := time.Now()
	a := &Activity{Quiet: time.Minute, now: func() time.Time { return now }}
	if a.Watching() {
		t.Fatal("watching before any request")
	}
	started := a.Started()
	a.Touch()
	select {
	case <-started:
	default:
		t.Fatal("first request did not signal")
	}
	if !a.Watching() {
		t.Fatal("not watching after a request")
	}
	now = now.Add(2 * time.Minute)
	if a.Watching() {
		t.Fatal("still watching after the quiet time")
	}
	streams := 1
	a.Streams = func() int { return streams }
	if !a.Watching() {
		t.Fatal("a converting stream is someone watching")
	}
}

// TestGatePausesAndResumes: work that someone's playback interrupts is
// cancelled at once and run again when they have stopped.
func TestGatePausesAndResumes(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s := &Service{Store: store, HLS: &hls.Manager{}, Activity: &Activity{Quiet: 150 * time.Millisecond}}
	g := s.gate()
	g.waitFor = 20 * time.Millisecond

	var runs atomic.Int32
	firstStarted := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- g.Do(ctx, func(ctx context.Context) error {
			if runs.Add(1) == 1 {
				close(firstStarted)
				<-ctx.Done() // a long FFmpeg run
				return ctx.Err()
			}
			return nil
		})
	}()
	<-firstStarted
	s.Activity.Touch() // someone presses play
	time.Sleep(50 * time.Millisecond)
	if got := s.SegmentState(); got != "paused" {
		t.Fatalf("state %q while watching", got)
	}
	select {
	case err := <-done:
		if err != nil || runs.Load() != 2 {
			t.Fatalf("err %v, runs %d", err, runs.Load())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("work did not resume after viewing stopped")
	}

	// In slow mode work goes on while people watch, one file at a time.
	st, _ := s.LoadSettings(ctx)
	st.Segments.WhileWatching = "slow"
	if err := s.SaveSettings(ctx, st); err != nil {
		t.Fatal(err)
	}
	s.Activity.Touch()
	if g.Workers() != 1 || g.Threads() != 1 {
		t.Fatalf("slow: %d workers, %d threads", g.Workers(), g.Threads())
	}
	ran := false
	if err := g.Do(ctx, func(context.Context) error { ran = true; return nil }); err != nil || !ran {
		t.Fatalf("slow mode did not run: %v", err)
	}
}

// TestSegmentUnits: a library's analysis covers each season once and each
// movie, without a user (the listings for viewers return nothing without
// one, which left background analysis with nothing to do).
func TestSegmentUnits(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	now := db.Now()
	lib := &domain.Library{ID: db.NewID(), Name: "Mixed", Kind: domain.LibraryAnime, Paths: []string{"/m"}, CreatedAt: now, UpdatedAt: now}
	must(store.Libraries().Insert(ctx, lib))
	item := func(it *domain.Item) *domain.Item {
		it.ID, it.LibraryID, it.AddedAt, it.UpdatedAt, it.SortTitle = db.NewID(), lib.ID, now, now, it.Title
		must(store.Items().Insert(ctx, it))
		return it
	}
	n := 0
	file := func(it *domain.Item, missing bool) {
		n++
		v := &domain.Version{ID: db.NewID(), ItemID: it.ID, VersionKey: "v", CreatedAt: now}
		must(store.Media().InsertVersion(ctx, v))
		f := &domain.MediaFile{ID: db.NewID(), VersionID: v.ID, LibraryID: lib.ID, PartIndex: 1,
			Path: filepath.Join("/m", it.ID), Size: 1, Mtime: now, ContentHash: it.ID, CreatedAt: now, UpdatedAt: now}
		must(store.Media().InsertFile(ctx, f))
		if missing {
			must(store.Media().MarkFileMissing(ctx, f.ID, now))
		}
	}
	show := item(&domain.Item{Kind: domain.ItemShow, GroupKey: "s", Title: "S"})
	season := item(&domain.Item{Kind: domain.ItemSeason, ParentID: show.ID, ShowID: show.ID, GroupKey: "s:1", Title: "Season 1"})
	for i := range 3 {
		file(item(&domain.Item{Kind: domain.ItemEpisode, ParentID: season.ID, ShowID: show.ID, GroupKey: fmt.Sprint("s:1:", i), Title: "E"}), false)
	}
	movie := item(&domain.Item{Kind: domain.ItemMovie, GroupKey: "m", Title: "M"})
	file(movie, false)
	gone := item(&domain.Item{Kind: domain.ItemMovie, GroupKey: "g", Title: "Gone"})
	file(gone, true)

	s := &Service{Store: store}
	units, err := s.segmentUnits(ctx, lib.ID)
	must(err)
	want := map[segmentUnit]bool{{id: season.ID, season: true}: true, {id: movie.ID}: true}
	if len(units) != len(want) {
		t.Fatalf("units %v, want %v", units, want)
	}
	for _, u := range units {
		if !want[u] {
			t.Fatalf("unexpected unit %v of %v", u, units)
		}
	}
}
