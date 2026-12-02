package subtitle

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// An anime release: an ASS track with a moving sign, and the fonts it needs
// attached to the file next to a cover picture.
func TestASSAndFonts(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	fp, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("no ffprobe")
	}
	dir := t.TempDir()
	ass := filepath.Join(dir, "in.ass")
	os.WriteFile(ass, []byte("[Script Info]\nScriptType: v4.00+\nPlayResX: 1280\nPlayResY: 720\n\n[V4+ Styles]\n"+
		"Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding\n"+
		"Style: Sign,Test Font,40,&H0000E5FF,&H000000FF,&H00301000,&H00000000,1,0,0,0,100,100,0,0,1,2,0,7,0,0,0,1\n\n[Events]\n"+
		"Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n"+
		"Dialogue: 0,0:00:00.50,0:00:01.50,Sign,,0,0,0,,{\\move(80,80,600,200)}Mija's crystal\n"), 0o600)
	font := filepath.Join(dir, "TestFont.ttf")
	os.WriteFile(font, []byte("\x00\x01\x00\x00 not really a font, but bytes to carry"), 0o600)
	cover := filepath.Join(dir, "cover.jpg")
	os.WriteFile(cover, []byte("\xff\xd8\xff a cover"), 0o600)
	video := filepath.Join(dir, "ep.mkv")
	out, err := exec.Command(ff, "-loglevel", "error", "-f", "lavfi", "-i", "color=size=64x36:duration=2", "-i", ass,
		"-map", "0", "-map", "1", "-c:v", "mpeg4", "-c:s", "copy",
		"-attach", font, "-metadata:s:t:0", "mimetype=application/x-truetype-font",
		"-attach", cover, "-metadata:s:t:1", "mimetype=image/jpeg", video).CombinedOutput()
	if err != nil {
		t.Fatalf("make the file: %v: %s", err, out)
	}

	x := &Extractor{FFmpeg: ff, FFprobe: fp, CacheDir: t.TempDir()}
	ctx := context.Background()
	text, err := x.ASS(ctx, "s1", video, 1, "en", "ass")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(text), `{\move(80,80,600,200)}Mija's crystal`) || !strings.Contains(string(text), "Style: Sign,Test Font") {
		t.Fatalf("styles or positions lost:\n%s", text)
	}

	fonts, err := x.Fonts(ctx, "f1", video)
	if err != nil {
		t.Fatal(err)
	}
	if len(fonts) != 1 || fonts[0].Name != "TestFont.ttf" {
		t.Fatalf("fonts: %+v", fonts)
	}
	data, err := os.ReadFile(fonts[0].Path)
	if err != nil || !strings.Contains(string(data), "bytes to carry") {
		t.Fatalf("font file: %v %q", err, data)
	}
	// Cached: a second call reads the list again.
	again, err := x.Fonts(ctx, "f1", video)
	if err != nil || len(again) != 1 {
		t.Fatalf("cached fonts: %v %+v", err, again)
	}
	if _, err := x.Fonts(ctx, "../f1", video); err == nil {
		t.Fatal("a key with a path in it must be refused")
	}
}
