package testmedia

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// AudioOptions describe an audio file.
type AudioOptions struct {
	Seconds float64           // default 1
	Tags    map[string]string // e.g. artist, album, title, track
	Cover   bool              // embed a small cover picture (MP3, FLAC and M4A)
	Hz      int               // tone; default 440
}

// MakeAudio writes a tone to path (the extension picks the format).
func MakeAudio(t testing.TB, path string, o AudioOptions) {
	t.Helper()
	Require(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if o.Seconds == 0 {
		o.Seconds = 1
	}
	if o.Hz == 0 {
		o.Hz = 440
	}
	dur := formatSeconds(o.Seconds)
	args := []string{"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=" + itoa(o.Hz) + ":duration=" + dur}
	ext := strings.ToLower(filepath.Ext(path))
	if o.Cover {
		// A picture file as the second input: a one-frame lavfi source with
		// -frames:v would end the audio early too.
		cover := filepath.Join(t.TempDir(), "cover.jpg")
		if out, err := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi",
			"-i", "color=c=red:size=64x64", "-frames:v", "1", cover).CombinedOutput(); err != nil {
			t.Fatalf("cover: %v\n%s", err, out)
		}
		args = append(args, "-i", cover, "-map", "0:a", "-map", "1:v", "-c:v", "mjpeg", "-disposition:v", "attached_pic")
		if ext == ".mp3" {
			args = append(args, "-id3v2_version", "3")
		}
	}
	switch ext {
	case ".mp3":
		args = append(args, "-c:a", "libmp3lame", "-b:a", "64k")
	case ".m4a":
		args = append(args, "-c:a", "aac", "-b:a", "64k")
	case ".opus":
		args = append(args, "-c:a", "libopus", "-b:a", "48k")
	case ".ogg":
		args = append(args, "-c:a", "libvorbis")
	}
	keys := make([]string, 0, len(o.Tags))
	for k := range o.Tags {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "-metadata", k+"="+o.Tags[k])
	}
	args = append(args, path)
	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg %v: %v\n%s", args, err, out)
	}
}
