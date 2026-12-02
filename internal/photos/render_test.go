package photos

import (
	"context"
	"image"
	_ "image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"muncher/internal/testmedia"
)

func size(t *testing.T, p string) (int, int) {
	t.Helper()
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, format, err := image.DecodeConfig(f)
	if err != nil || format != "jpeg" {
		t.Fatalf("%s: %s %v", p, format, err)
	}
	return c.Width, c.Height
}

func TestPictures(t *testing.T) {
	testmedia.Require(t)
	ff, _ := exec.LookPath("ffmpeg")
	dir := t.TempDir()
	r := NewRenderer(ff, filepath.Join(dir, "cache"))
	ctx := context.Background()

	// A portrait taken sideways (orientation 6) comes out upright and small.
	p := filepath.Join(dir, "side.jpg")
	testmedia.MakePhoto(t, p, testmedia.PhotoOptions{Width: 1200, Height: 900, Orientation: 6})
	thumb, err := r.Picture(ctx, Source{FileID: "a", Path: p, ContentHash: "h1", Format: "jpeg", Orientation: 6}, Thumb)
	if err != nil {
		t.Fatal(err)
	}
	if w, h := size(t, thumb); w != 360 || h != 480 {
		t.Fatalf("thumb: %dx%d", w, h)
	}
	// Made once, then from the cache.
	st, _ := os.Stat(thumb)
	again, _ := r.Picture(ctx, Source{FileID: "a", Path: p, ContentHash: "h1", Format: "jpeg", Orientation: 6}, Thumb)
	st2, _ := os.Stat(again)
	if again != thumb || !st.ModTime().Equal(st2.ModTime()) {
		t.Fatal("not cached")
	}
	view, _ := r.Picture(ctx, Source{FileID: "a", Path: p, ContentHash: "h1", Format: "jpeg", Orientation: 6}, View)
	if w, h := size(t, view); w != 900 || h != 1200 {
		t.Fatalf("view is not made larger than the photo: %dx%d", w, h)
	}

	// A RAW file shows its preview when LibRaw cannot develop it.
	raw := filepath.Join(dir, "x.dng")
	testmedia.MakeRAW(t, raw, testmedia.PhotoOptions{Width: 600, Height: 400})
	pic, err := r.Picture(ctx, Source{FileID: "b", Path: raw, ContentHash: "h2", Format: "raw", Orientation: 1}, Thumb)
	if err != nil {
		t.Fatal(err)
	}
	if w, h := size(t, pic); w != 480 || h != 320 {
		t.Fatalf("raw: %dx%d", w, h)
	}

	// A home video: a frame of it.
	clip := filepath.Join(dir, "clip.mp4")
	testmedia.Make(t, clip, testmedia.Options{Seconds: 2, Size: "320x240"})
	if pic, err = r.Picture(ctx, Source{FileID: "c", Path: clip, ContentHash: "h3", Format: "video"}, Thumb); err != nil {
		t.Fatal(err)
	}
	if w, h := size(t, pic); w != 320 || h != 240 {
		t.Fatalf("video: %dx%d", w, h)
	}
	short := filepath.Join(dir, "short.mp4")
	testmedia.Make(t, short, testmedia.Options{Seconds: 0.5})
	if _, err = r.Picture(ctx, Source{FileID: "d", Path: short, ContentHash: "h4", Format: "video"}, Thumb); err != nil {
		t.Fatalf("short clip: %v", err)
	}

	// HEIC, where heif-enc can make one.
	heic := filepath.Join(dir, "x.heic")
	testmedia.MakeHEIC(t, heic, testmedia.PhotoOptions{Width: 640, Height: 480})
	if pic, err = r.Picture(ctx, Source{FileID: "e", Path: heic, ContentHash: "h5", Format: "heic"}, Thumb); err != nil {
		t.Fatal(err)
	}
	if w, h := size(t, pic); w != 480 || h != 360 {
		t.Fatalf("heic: %dx%d", w, h)
	}
}
