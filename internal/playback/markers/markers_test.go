package markers

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"muncher/internal/db"
	"muncher/internal/db/sqlite"
	"muncher/internal/domain"
)

func TestFromChapters(t *testing.T) {
	ch := []*domain.Chapter{
		{StartMs: 0, Title: "Previously on"},
		{StartMs: 45_000, Title: "Opening"},
		{StartMs: 95_000, Title: "Chapter 3"},
		{StartMs: 2_500_000, EndMs: 2_600_000, Title: "End Credits"},
		{StartMs: 2_600_000, Title: "Next time on Lost"},
		{StartMs: 2_650_000, Title: "Intro"}, // second intro ignored
	}
	got := FromChapters(ch, 2_700_000)
	want := map[string][2]int64{
		domain.MarkerRecap: {0, 45_000}, domain.MarkerIntro: {45_000, 95_000},
		domain.MarkerCredits: {2_500_000, 2_600_000}, domain.MarkerPreview: {2_600_000, 2_650_000},
	}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for _, m := range got {
		if w := want[m.Kind]; m.StartMs != w[0] || m.EndMs != w[1] || m.Source != domain.MarkerFromChapter {
			t.Fatalf("%s: %+v", m.Kind, m)
		}
	}
	if len(FromChapters([]*domain.Chapter{{Title: "Chapter 1"}, {StartMs: 10, Title: "Introduction to physics"}}, 100)) != 0 {
		t.Fatal("ordinary chapter names must not become markers")
	}
}

func TestCompareSynthetic(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	shared := make([]uint32, 250) // ~31 s
	for i := range shared {
		shared[i] = r.Uint32()
	}
	mk := func(before, after int) []uint32 {
		var out []uint32
		for range before {
			out = append(out, r.Uint32())
		}
		for _, v := range shared {
			if r.Intn(10) == 0 {
				v ^= 1 << uint(r.Intn(32)) // a little noise
			}
			out = append(out, v)
		}
		for range after {
			out = append(out, r.Uint32())
		}
		return out
	}
	a, b := mk(100, 400), mk(700, 50)
	m, ok := Compare(a, b)
	if !ok || m.AStart != 100 || m.BStart != 700 || m.AEnd-m.AStart != 250 {
		t.Fatalf("%+v %v", m, ok)
	}
	if _, ok := Compare(mk(10, 10)[:5], nil); ok {
		t.Fatal("empty input matched")
	}
}

// TestDetectIntros builds three "episodes" that share a 30-second theme at
// different times between unrelated noise, and expects each intro found.
func TestDetectIntros(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("ffmpeg is required in CI")
		}
		t.Skip("no ffmpeg")
	}
	ctx := context.Background()
	if !Available(ctx, ffmpeg) {
		t.Skip("FFmpeg without Chromaprint")
	}
	dir := t.TempDir()
	theme := "aevalsrc=exprs='0.5*sin(2*PI*t*(330+110*floor(mod(t*3\\,7))))+0.3*sin(2*PI*t*(660+55*floor(mod(t*5\\,4))))':s=44100:d=30"
	starts := []float64{20, 47, 6}
	var files []string
	for i, pre := range starts {
		p := filepath.Join(dir, fmt.Sprintf("e%d.mkv", i))
		graph := fmt.Sprintf("anoisesrc=d=%g:c=pink:seed=%d:a=0.4,aformat=sample_rates=44100:channel_layouts=mono[a];"+
			"%s,aformat=sample_rates=44100:channel_layouts=mono[b];"+
			"anoisesrc=d=%g:c=brown:seed=%d:a=0.4,aformat=sample_rates=44100:channel_layouts=mono[c];"+
			"[a][b][c]concat=n=3:v=0:a=1[out]", pre, 100+i, theme, 120-30-pre, 200+i)
		out, err := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "color=black:s=64x36:d=120",
			"-filter_complex", graph, "-map", "0:v", "-map", "[out]", "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-shortest", p).CombinedOutput()
		if err != nil {
			t.Fatalf("%v %s", err, out)
		}
		files = append(files, p)
	}

	store, err := sqlite.Open(ctx, filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	must(t, store.Migrate(ctx))
	now := db.Now()
	lib := &domain.Library{ID: db.NewID(), Name: "TV", Kind: domain.LibraryShows, Paths: []string{dir}, CreatedAt: now, UpdatedAt: now}
	must(t, store.Libraries().Insert(ctx, lib))
	show := &domain.Item{ID: db.NewID(), LibraryID: lib.ID, Kind: domain.ItemShow, GroupKey: "s", Title: "S", SortTitle: "s", AddedAt: now, UpdatedAt: now}
	must(t, store.Items().Insert(ctx, show))
	one := 1
	season := &domain.Item{ID: db.NewID(), LibraryID: lib.ID, Kind: domain.ItemSeason, ParentID: show.ID, ShowID: show.ID, GroupKey: "s:1",
		Title: "Season 1", SortTitle: "season 1", IndexNumber: &one, AddedAt: now, UpdatedAt: now}
	must(t, store.Items().Insert(ctx, season))
	var versions []string
	for i, f := range files {
		n := i + 1
		ep := &domain.Item{ID: db.NewID(), LibraryID: lib.ID, Kind: domain.ItemEpisode, ParentID: season.ID, ShowID: show.ID,
			GroupKey: fmt.Sprintf("s:1:%d", n), Title: fmt.Sprintf("E%d", n), SortTitle: "e", IndexNumber: &n, ParentIndexNumber: &one,
			AddedAt: now, UpdatedAt: now}
		must(t, store.Items().Insert(ctx, ep))
		dur := int64(120_000)
		v := &domain.Version{ID: db.NewID(), ItemID: ep.ID, VersionKey: "v", DurationMs: &dur, CreatedAt: now}
		must(t, store.Media().InsertVersion(ctx, v))
		must(t, store.Media().UpdateVersionMedia(ctx, v))
		must(t, store.Media().InsertFile(ctx, &domain.MediaFile{ID: db.NewID(), VersionID: v.ID, LibraryID: lib.ID, PartIndex: 1,
			Path: f, Size: int64(i + 1), Mtime: now, ContentHash: fmt.Sprint(i), CreatedAt: now, UpdatedAt: now}))
		versions = append(versions, v.ID)
	}
	// The third episode has a chapter-named intro: chapters win, no detection.
	files3, _ := store.Media().ListFilesByVersion(ctx, versions[2])
	must(t, store.Media().ReplaceChapters(ctx, files3[0].ID, []*domain.Chapter{
		{ID: db.NewID(), FileID: files3[0].ID, Index: 0, StartMs: 0, EndMs: 6000, Title: "Cold open"},
		{ID: db.NewID(), FileID: files3[0].ID, Index: 1, StartMs: 6000, EndMs: 36000, Title: "Opening"},
	}))

	det := &Detector{FFmpeg: ffmpeg, CacheDir: dir, Store: store}
	must(t, det.AnalyseSeason(ctx, season.ID))
	for i, vid := range versions {
		ms, err := store.Playback().Markers(ctx, vid)
		must(t, err)
		if len(ms) != 1 || ms[0].Kind != domain.MarkerIntro {
			t.Fatalf("episode %d: %+v", i+1, ms)
		}
		m := ms[0]
		// The end, where skipping lands, must be accurate; the start may be
		// a little early, which only shows the button sooner.
		start, end := float64(m.StartMs)/1000, float64(m.EndMs)/1000
		if start > starts[i]+1 || start < starts[i]-1.5 || math.Abs(end-(starts[i]+30)) > 1.5 {
			t.Fatalf("episode %d: intro %.1f–%.1f s, want %.0f–%.0f s (%s)", i+1, start, end, starts[i], starts[i]+30, m.Source)
		}
		wantSource := domain.MarkerDetected
		if i == 2 {
			wantSource = domain.MarkerFromChapter
		}
		if m.Source != wantSource {
			t.Fatalf("episode %d: source %s", i+1, m.Source)
		}
	}
	// Unchanged season: skipped (FFmpeg is not even needed).
	det.FFmpeg = "/nonexistent"
	must(t, det.AnalyseSeason(ctx, season.ID))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
