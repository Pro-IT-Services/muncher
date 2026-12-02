// Package testmedia generates tiny real media files with FFmpeg for tests.
// Without ffmpeg, tests that need it are skipped locally and fail in CI.
package testmedia

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Options describe a clip.
type Options struct {
	Seconds    float64 // default 1
	VideoCodec string  // libx264 (default), libx265, libvpx-vp9
	Audio      bool
	HDR10      bool // libx265 only: 10-bit BT.2020 PQ
	Chapters   bool // two chapters (Matroska or MP4)
	Size       string
	Language   string // audio language tag
	// CreationTime is the recording time a camera writes (RFC 3339).
	CreationTime string
}

// Require skips (or fails in CI) when ffmpeg or ffprobe is missing.
func Require(t testing.TB) {
	t.Helper()
	for _, bin := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(bin); err != nil {
			if os.Getenv("CI") != "" {
				t.Fatalf("%s is required in CI", bin)
			}
			t.Skipf("%s not installed", bin)
		}
	}
}

// Make writes a clip to path (the extension picks the container).
func Make(t testing.TB, path string, o Options) {
	t.Helper()
	Require(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if o.Seconds == 0 {
		o.Seconds = 1
	}
	if o.VideoCodec == "" {
		o.VideoCodec = "libx264"
	}
	if o.Size == "" {
		o.Size = "320x180"
	}
	dur := formatSeconds(o.Seconds)
	args := []string{"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=" + o.Size + ":rate=24:duration=" + dur}
	if o.Audio {
		args = append(args, "-f", "lavfi", "-i", "sine=frequency=440:duration="+dur)
	}
	var meta string
	if o.Chapters {
		meta = filepath.Join(t.TempDir(), "chapters.txt")
		half := int(o.Seconds * 500)
		content := ";FFMETADATA1\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=0\nEND=" + itoa(half) +
			"\ntitle=Opening\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=" + itoa(half) + "\nEND=" + itoa(int(o.Seconds*1000)) + "\ntitle=Ending\n"
		if err := os.WriteFile(meta, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, "-i", meta)
	}
	args = append(args, "-map", "0:v")
	if o.Audio {
		args = append(args, "-map", "1:a", "-c:a", "aac", "-b:a", "64k")
		if o.Language != "" {
			args = append(args, "-metadata:s:a:0", "language="+o.Language)
		}
	}
	if o.Chapters {
		idx := "1"
		if o.Audio {
			idx = "2"
		}
		args = append(args, "-map_chapters", idx)
	}
	args = append(args, "-c:v", o.VideoCodec)
	switch {
	case o.HDR10:
		args = append(args, "-pix_fmt", "yuv420p10le",
			"-x265-params", "log-level=error:colorprim=bt2020:transfer=smpte2084:colormatrix=bt2020nc",
			"-color_primaries", "bt2020", "-color_trc", "smpte2084", "-colorspace", "bt2020nc")
	case o.VideoCodec == "libx265":
		args = append(args, "-x265-params", "log-level=error", "-pix_fmt", "yuv420p")
	case o.VideoCodec == "libx264":
		args = append(args, "-preset", "ultrafast", "-pix_fmt", "yuv420p")
	}
	if filepath.Ext(path) == ".mp4" {
		args = append(args, "-movflags", "+faststart")
	}
	if o.CreationTime != "" {
		args = append(args, "-metadata", "creation_time="+o.CreationTime)
	}
	args = append(args, path)
	cmd := exec.Command("ffmpeg", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg %v: %v\n%s", args, err, out)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func formatSeconds(s float64) string {
	ms := int(s * 1000)
	return itoa(ms/1000) + "." + pad3(ms%1000)
}

func pad3(n int) string {
	s := itoa(n)
	for len(s) < 3 {
		s = "0" + s
	}
	return s
}
