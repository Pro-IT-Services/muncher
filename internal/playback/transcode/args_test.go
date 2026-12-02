package transcode

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"muncher/internal/playback/decision"
)

var update = flag.Bool("update", false, "rewrite testdata/args.golden")

var (
	srcH264 = decision.Source{Container: "mkv", Video: &decision.Video{Index: 0, Codec: "h264", Profile: "High", Width: 1920, Height: 1080, BitDepth: 8},
		Audio: []decision.Audio{{Index: 1, Codec: "ac3", Channels: 6, Default: true}}}
	srcHDR = decision.Source{Container: "mkv", Video: &decision.Video{Index: 0, Codec: "hevc", Profile: "Main 10", Width: 3840, Height: 2160, BitDepth: 10, HDR: "HDR10"},
		Audio:     []decision.Audio{{Index: 1, Codec: "truehd", Channels: 8, Default: true}},
		Subtitles: []decision.Subtitle{{ID: "pgs", Index: 4, Codec: "hdmv_pgs_subtitle"}}}
	allDecode = map[string]bool{"h264": true, "hevc": true, "hevc10": true, "av1": true}
)

type scenario struct {
	name  string
	src   decision.Source
	req   decision.Request
	start float64
	chunk int
}

var scenarios = []scenario{
	{"remux h264 ac3 to aac", srcH264, decision.Request{AudioIndex: -1}, 0, 0},
	{"remux restart at a keyframe", srcH264, decision.Request{AudioIndex: -1}, 125.459, 31},
	{"transcode 4K HDR10 to 1080p SDR", srcHDR, decision.Request{AudioIndex: -1}, 0, 0},
	{"transcode 4K HDR10 with PGS burned, from 60 s", srcHDR, decision.Request{AudioIndex: -1, SubtitleID: "pgs"}, 60, 10},
	{"transcode 1080p under 3 Mbit/s", srcH264, decision.Request{AudioIndex: -1, MaxBitrate: 3_000_000}, 0, 0},
}

func TestArgsGolden(t *testing.T) {
	chrome, _ := decision.BuiltIn("chrome")
	var b strings.Builder
	for _, sc := range scenarios {
		plan := decision.Decide(sc.src, chrome, sc.req)
		backends := []Backend{Software, NVENC, QSV, VAAPI, VideoToolbox}
		if plan.Video == nil {
			backends = []Backend{Software}
		}
		for _, be := range backends {
			hw := Hardware{Backend: be, Device: "/dev/dri/renderD128", Decode: allDecode}
			args := Args(Job{Input: "/media/in.mkv", Plan: plan, Src: sc.src, Start: sc.start, StartChunk: sc.chunk, OutDir: "/tmp/s"}, hw)
			fmt.Fprintf(&b, "## %s [%s]\n%s\n\n", sc.name, be, strings.Join(args, " "))
		}
	}
	got := b.String()
	golden := filepath.Join("testdata", "args.golden")
	if *update {
		os.MkdirAll("testdata", 0o755)
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run with -update)", err)
	}
	if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("FFmpeg arguments changed; run with -update and review the diff\n%s", got)
	}
}

// The input path is one argument, never parsed by FFmpeg as options or a
// filter graph, whatever characters it contains.
func TestArgsKeepPathsWhole(t *testing.T) {
	chrome, _ := decision.BuiltIn("chrome")
	plan := decision.Decide(srcH264, chrome, decision.Request{AudioIndex: -1, ForceTranscode: true})
	odd := "/media/Movie [2020]; -y, scale=1:1 'x'.mkv"
	args := Args(Job{Input: odd, Plan: plan, Src: srcH264, OutDir: "/tmp/s"}, Hardware{Backend: Software})
	for i, a := range args {
		if a == "-i" && args[i+1] != odd {
			t.Fatalf("input split: %q", args[i+1])
		}
		if a != odd && strings.Contains(a, "Movie [2020]") {
			t.Fatalf("path leaked into %q", a)
		}
	}
}

// TestDetect reports which backends work here. It never fails for missing
// hardware, but MUNCHER_EXPECT_HW=nvenc (for example) makes it required.
func TestDetect(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	d := Detect(context.Background(), ffmpeg, t.TempDir())
	t.Logf("processor: %.0f fps", d.SoftwareFPS)
	for _, dev := range d.Ranked(nil) {
		t.Logf("%s %q (%s, built-in=%v)", dev.ID, dev.Name, dev.Vendor, dev.BuiltIn)
		for _, r := range dev.Results {
			t.Logf("  %-12s encode=%v encodes=%v decode=%v tonemap=%v fps=%.0f %s", r.Backend, r.Encode, r.Encodes, r.Decode, r.ToneMap, r.FPS, r.Error)
		}
	}
	if want := os.Getenv("MUNCHER_EXPECT_HW"); want != "" {
		for _, w := range strings.Split(want, ",") {
			if d.Hardware(Backend(w)).Backend != Backend(w) {
				t.Errorf("%s expected to work", w)
			}
		}
	}
}
