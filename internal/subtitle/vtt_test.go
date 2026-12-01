package subtitle

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
)

func TestSRTToVTT(t *testing.T) {
	srt := "\xef\xbb\xbf1\r\n00:00:01,500 --> 00:00:03,000\r\nHello\r\nthere\r\n\r\n2\r\n00:01:02,003 --> 00:01:04,000\r\n<i>Bye</i>\r\n"
	got := string(SRTToVTT([]byte(srt), "en"))
	want := "WEBVTT\n\n00:00:01.500 --> 00:00:03.000\nHello\nthere\n\n00:01:02.003 --> 00:01:04.000\n<i>Bye</i>\n\n"
	if got != want {
		t.Fatalf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestLegacyEncodings(t *testing.T) {
	slovak := "Ďakujem, že ste prišli. Šťastnú cestu!"
	cp1250, _ := charmap.Windows1250.NewEncoder().String(slovak)
	if got := string(ToUTF8([]byte(cp1250), "sk")); got != slovak {
		t.Fatalf("cp1250: %q", got)
	}
	french := "Ça va très bien, merci."
	cp1252, _ := charmap.Windows1252.NewEncoder().String(french)
	if got := string(ToUTF8([]byte(cp1252), "fr")); got != french {
		t.Fatalf("cp1252: %q", got)
	}
	if got := string(ToUTF8([]byte("už UTF-8"), "sk")); got != "už UTF-8" {
		t.Fatal("valid UTF-8 changed")
	}
	if !strings.HasPrefix(string(VTT([]byte("00:00.000 --> 00:01.000\nx"), "")), "WEBVTT") {
		t.Fatal("VTT header")
	}
}

func TestExtractEmbeddedAndASS(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("ffmpeg is required in CI")
		}
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	ass := filepath.Join(dir, "s.ass")
	os.WriteFile(ass, []byte("[Script Info]\nScriptType: v4.00+\n\n[V4+ Styles]\nFormat: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding\nStyle: Default,Arial,20,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,1,0,2,10,10,10,1\n\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\nDialogue: 0,0:00:01.00,0:00:02.50,Default,,0,0,0,,{\\i1}Ahoj{\\i0} sv\xc4\x9bte\n"), 0o644)
	mkv := filepath.Join(dir, "v.mkv")
	out, err := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "color=black:s=160x90:d=3",
		"-i", ass, "-map", "0", "-map", "1", "-c:v", "libx264", "-c:s", "copy", mkv).CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	x := &Extractor{FFmpeg: ffmpeg, CacheDir: dir}
	for _, tc := range []struct {
		file  string
		index int
	}{{mkv, 1}, {ass, -1}} {
		vtt, err := x.WebVTT(context.Background(), "k"+strconv.Itoa(tc.index+1), tc.file, tc.index, "ces")
		if err != nil {
			t.Fatal(err)
		}
		s := string(vtt)
		if !strings.HasPrefix(s, "WEBVTT") || !strings.Contains(s, "00:01.000 --> 00:02.500") || !strings.Contains(s, "světe") {
			t.Fatalf("%s:\n%s", tc.file, s)
		}
	}
	// Cached: works without FFmpeg.
	x.FFmpeg = "/nonexistent"
	if _, err := x.WebVTT(context.Background(), "k2", mkv, 1, ""); err != nil {
		t.Fatalf("cache: %v", err)
	}
	if _, err := x.WebVTT(context.Background(), "../x", mkv, 1, ""); err == nil {
		t.Fatal("path in cache key accepted")
	}
}
