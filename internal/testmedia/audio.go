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
	// Chapters names chapters of equal length (M4A, M4B, MP3, FLAC).
	Chapters []string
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
	if len(o.Chapters) > 0 {
		meta := ";FFMETADATA1\n"
		step := int(o.Seconds*1000) / len(o.Chapters)
		for i, c := range o.Chapters {
			meta += "[CHAPTER]\nTIMEBASE=1/1000\nSTART=" + itoa(i*step) + "\nEND=" + itoa((i+1)*step) + "\ntitle=" + c + "\n"
		}
		mf := filepath.Join(t.TempDir(), "chapters.txt")
		if err := os.WriteFile(mf, []byte(meta), 0o600); err != nil {
			t.Fatal(err)
		}
		idx := "1"
		if o.Cover {
			idx = "2"
		}
		// Inputs before outputs: the cover's maps came earlier, so with a
		// cover this input goes in front of them.
		if o.Cover {
			at := 0
			for i, a := range args {
				if a == "-map" {
					at = i
					break
				}
			}
			args = append(args[:at], append([]string{"-i", mf}, args[at:]...)...)
			args = append(args, "-map_chapters", idx)
		} else {
			args = append(args, "-i", mf, "-map", "0:a", "-map_chapters", idx)
		}
	}
	switch ext {
	case ".mp3":
		args = append(args, "-c:a", "libmp3lame", "-b:a", "64k")
	case ".m4a", ".m4b":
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
