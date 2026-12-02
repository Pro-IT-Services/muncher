package photos

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"testing"

	"muncher/internal/testmedia"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-4 }

func TestReadInfoJPEG(t *testing.T) {
	p := filepath.Join(t.TempDir(), "IMG_0001.JPG")
	testmedia.MakePhoto(t, p, testmedia.PhotoOptions{Width: 80, Height: 60, Make: "Canon", Model: "Canon EOS R6",
		Lens: "RF24-105mm F4 L IS USM", TakenAt: "2023:07:14 18:22:05", Orientation: 6, Lat: 48.1440, Lon: 17.1130})
	info, err := ReadInfo(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Format != "jpeg" || info.Width != 80 || info.Height != 60 || info.Make != "Canon" || info.Model != "Canon EOS R6" ||
		info.Lens != "RF24-105mm F4 L IS USM" || info.TakenAt != "2023-07-14T18:22:05" || info.Orientation != 6 ||
		info.Exposure != "1/250" || info.Aperture != 2.8 || info.ISO != 400 || info.FocalMm != 50 {
		t.Fatalf("info: %+v", info)
	}
	if !info.HasGPS || !near(info.Latitude, 48.1440) || !near(info.Longitude, 17.1130) || info.Altitude == nil || *info.Altitude != 134 {
		t.Fatalf("gps: %+v", info)
	}
	// South and west.
	testmedia.MakePhoto(t, p, testmedia.PhotoOptions{Lat: -33.8568, Lon: -70.65})
	info, _ = ReadInfo(p)
	if !near(info.Latitude, -33.8568) || !near(info.Longitude, -70.65) {
		t.Fatalf("south west: %+v", info)
	}
}

func TestReadInfoOthers(t *testing.T) {
	dir := t.TempDir()
	// A file with no EXIF still has a size; nonsense is not an error.
	plain := filepath.Join(dir, "plain.jpg")
	testmedia.MakePhoto(t, plain, testmedia.PhotoOptions{Width: 30, Height: 20})
	if info, err := ReadInfo(plain); err != nil || info.Width != 30 || info.TakenAt != "" {
		t.Fatalf("plain: %+v %v", info, err)
	}
	junk := filepath.Join(dir, "junk.jpg")
	os.WriteFile(junk, []byte{0xFF, 0xD8, 0xFF, 0xE1, 0xFF, 0xFF, 'E', 'x', 'i', 'f', 0, 0, 'I', 'I', 42, 0, 0xFF, 0xFF, 0xFF, 0x7F}, 0o644)
	if _, err := ReadInfo(junk); err != nil {
		t.Fatalf("junk: %v", err)
	}
	// A RAW file: EXIF from its own directory, the preview it carries.
	raw := filepath.Join(dir, "DSC_0042.NEF")
	testmedia.MakeRAW(t, raw, testmedia.PhotoOptions{Width: 120, Height: 80, Make: "NIKON CORPORATION", Model: "NIKON Z 6",
		TakenAt: "2022:01:02 03:04:05", Orientation: 8})
	info, err := ReadInfo(raw)
	if err != nil || info.Format != "raw" || info.Model != "NIKON Z 6" || info.TakenAt != "2022-01-02T03:04:05" || info.Orientation != 8 {
		t.Fatalf("raw: %+v %v", info, err)
	}
	prev, err := Preview(raw)
	if err != nil || !bytes.HasPrefix(prev, []byte{0xFF, 0xD8}) {
		t.Fatalf("preview: %d %v", len(prev), err)
	}
	if Format("x.CR3") != "raw" || Format("x.heic") != "heic" || Format("x.txt") != "" || !BrowserFormat("webp") || BrowserFormat("heic") {
		t.Fatal("formats")
	}
}

func TestReadInfoHEIC(t *testing.T) {
	p := filepath.Join(t.TempDir(), "IMG_0002.HEIC")
	testmedia.MakeHEIC(t, p, testmedia.PhotoOptions{Width: 96, Height: 64, Make: "Apple", Model: "iPhone 15",
		TakenAt: "2024:05:06 07:08:09", Lat: 64.1466, Lon: -21.9426})
	info, err := ReadInfo(p)
	if err != nil || info.Format != "heic" || info.Width != 96 || info.Height != 64 {
		t.Fatalf("heic: %+v %v", info, err)
	}
	if info.Make != "Apple" || info.TakenAt != "2024-05-06T07:08:09" || !info.HasGPS || !near(info.Latitude, 64.1466) {
		t.Fatalf("heic exif: %+v", info)
	}
}

func TestScanJPEG(t *testing.T) {
	jpg := filepath.Join(t.TempDir(), "a.jpg")
	testmedia.MakePhoto(t, jpg, testmedia.PhotoOptions{Width: 400, Height: 300})
	b, _ := os.ReadFile(jpg)
	blob := append(append([]byte("junk header ... \xFF\xD8\xFF broken"), b...), []byte("trailing")...)
	if got := scanJPEG(blob); !bytes.Equal(got, b) {
		t.Fatalf("scan found %d bytes, want %d", len(got), len(b))
	}
}
