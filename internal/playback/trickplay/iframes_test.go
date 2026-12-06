package trickplay

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func box(kind string, n int) []byte {
	b := make([]byte, n)
	binary.BigEndian.PutUint32(b, uint32(n))
	copy(b[4:], kind)
	return b
}

func TestReadIFramesFindsEachFragment(t *testing.T) {
	var file []byte
	for _, b := range [][]byte{box("ftyp", 28), box("moov", 700), box("moof", 100), box("mdat", 3000),
		box("moof", 100), box("mdat", 4000), box("mfra", 50)} {
		file = append(file, b...)
	}
	path := filepath.Join(t.TempDir(), "iframes.mp4")
	if err := os.WriteFile(path, file, 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := readIFrames(path)
	if err != nil {
		t.Fatal(err)
	}
	if set.InitLength != 728 || len(set.Frames) != 2 {
		t.Fatalf("init %d, frames %v", set.InitLength, set.Frames)
	}
	if set.Frames[0] != (IFrame{728, 3100}) || set.Frames[1] != (IFrame{3828, 4100}) {
		t.Fatalf("frames %v", set.Frames)
	}
	set.IntervalMs = 10_000
	pl := string(set.Playlist("iframes.mp4"))
	for _, want := range []string{"#EXT-X-I-FRAMES-ONLY", `#EXT-X-MAP:URI="iframes.mp4",BYTERANGE="728@0"`,
		"#EXTINF:10.000,\n#EXT-X-BYTERANGE:3100@728\niframes.mp4", "#EXT-X-BYTERANGE:4100@3828", "#EXT-X-ENDLIST"} {
		if !strings.Contains(pl, want) {
			t.Errorf("playlist lacks %q:\n%s", want, pl)
		}
	}
	if bw := set.Bandwidth(); bw != 4100*8/10 {
		t.Errorf("bandwidth %d", bw)
	}
}

func TestReadIFramesRejectsAnEmptyVideo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "iframes.mp4")
	_ = os.WriteFile(path, append(box("ftyp", 28), box("moov", 100)...), 0o600)
	if _, err := readIFrames(path); err == nil {
		t.Fatal("no fragments should be an error")
	}
}
