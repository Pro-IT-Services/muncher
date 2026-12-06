package trickplay

import (
	"context"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"muncher/internal/db"
	"muncher/internal/db/sqlite"
	"muncher/internal/domain"
)

func TestGenerate(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("ffmpeg is required in CI")
		}
		t.Skip("no ffmpeg")
	}
	ctx := context.Background()
	dir := t.TempDir()
	clip := filepath.Join(dir, "c.mp4")
	if out, err := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-f", "lavfi",
		"-i", "testsrc2=size=1280x544:rate=24:duration=35", "-c:v", "libx264", "-preset", "ultrafast",
		"-g", "48", clip).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	store, err := sqlite.Open(ctx, filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	now := db.Now()
	lib := &domain.Library{ID: db.NewID(), Name: "M", Kind: domain.LibraryMovies, Paths: []string{dir}, CreatedAt: now, UpdatedAt: now}
	must(t, store.Libraries().Insert(ctx, lib))
	it := &domain.Item{ID: db.NewID(), LibraryID: lib.ID, Kind: domain.ItemMovie, GroupKey: "c", Title: "C", SortTitle: "c", AddedAt: now, UpdatedAt: now}
	must(t, store.Items().Insert(ctx, it))
	dur := int64(35_000)
	v := &domain.Version{ID: db.NewID(), ItemID: it.ID, VersionKey: "c", DurationMs: &dur, CreatedAt: now}
	must(t, store.Media().InsertVersion(ctx, v))
	must(t, store.Media().UpdateVersionMedia(ctx, v))
	f := &domain.MediaFile{ID: db.NewID(), VersionID: v.ID, LibraryID: lib.ID, PartIndex: 1, Path: clip, Size: 1,
		Mtime: now, ContentHash: "h", Container: "mp4", DurationMs: &dur, CreatedAt: now, UpdatedAt: now}
	must(t, store.Media().InsertFile(ctx, f))
	w, h := 1280, 544
	must(t, store.InTx(ctx, func(r db.Repos) error {
		return r.Media().ReplaceStreams(ctx, f.ID, []*domain.Stream{{ID: db.NewID(), FileID: f.ID, Index: 0, Kind: "video", Codec: "h264", Width: &w, Height: &h}})
	}))
	must(t, store.Items().RefreshAvailability(ctx, lib.ID))

	g := &Generator{FFmpeg: ffmpeg, CacheDir: dir, Store: store}
	ids, err := store.Playback().VersionsWithoutTrickplay(ctx, 10)
	must(t, err)
	if len(ids) != 1 {
		t.Fatalf("versions without thumbnails: %v", ids)
	}
	must(t, g.Generate(ctx, v.ID))
	must(t, g.GenerateMissing(ctx, nil))
	tp, err := store.Playback().Trickplay(ctx, v.ID)
	must(t, err)
	if len(tp) != 1 || tp[0].ThumbCount != 4 || tp[0].Height != 136 || tp[0].Width != Width {
		t.Fatalf("trickplay: %+v", tp[0])
	}
	p, err := g.Sheet(v.ID, Width, 0)
	must(t, err)
	fh, _ := os.Open(p)
	cfg, err := jpeg.DecodeConfig(fh)
	fh.Close()
	must(t, err)
	if cfg.Width != Width*Cols || cfg.Height != 136*Rows {
		t.Fatalf("sheet %dx%d", cfg.Width, cfg.Height)
	}
	if _, err := g.Sheet(v.ID, Width, 1); err == nil {
		t.Fatal("only one sheet expected")
	}
	if _, err := g.Sheet("../x", Width, 0); err == nil {
		t.Fatal("path in version id accepted")
	}

	// The same thumbnails as an I-frame video for Apple's players: one fragment each.
	set, err := g.IFrames(ctx, tp[0])
	must(t, err)
	if len(set.Frames) != 4 || set.InitLength <= 0 || set.Width != Width || set.Height != 136 {
		t.Fatalf("i-frames: %+v", set)
	}
	again, err := g.IFrames(ctx, tp[0])
	must(t, err)
	if again != set {
		t.Fatal("the I-frame video was not reused")
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
