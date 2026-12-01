package decision

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite testdata/matrix.golden")

// fixture is a real-world kind of file. When a playback bug is reported,
// add the file's shape here and fix the decision until the golden output
// is right.
type fixture struct {
	name string
	src  Source
	req  Request
}

var (
	h264High41 = &Video{Index: 0, Codec: "h264", Profile: "High", Level: 41, Width: 1920, Height: 1080, BitDepth: 8, Bitrate: 9_000_000}
	h264High51 = &Video{Index: 0, Codec: "h264", Profile: "High", Level: 51, Width: 3840, Height: 2160, BitDepth: 8, Bitrate: 40_000_000}
	h264Hi10   = &Video{Index: 0, Codec: "h264", Profile: "High 10", Level: 51, Width: 1920, Height: 1080, BitDepth: 10, Bitrate: 6_000_000}
	hevcSDR    = &Video{Index: 0, Codec: "hevc", Profile: "Main", Level: 120, Width: 1920, Height: 1080, BitDepth: 8, Bitrate: 4_000_000}
	hevcHDR10  = &Video{Index: 0, Codec: "hevc", Profile: "Main 10", Level: 153, Width: 3840, Height: 2160, BitDepth: 10, HDR: "HDR10", Bitrate: 50_000_000}
	hevcDV8    = &Video{Index: 0, Codec: "hevc", Profile: "Main 10", Level: 153, Width: 3840, Height: 2160, BitDepth: 10, HDR: "Dolby Vision, HDR10", Bitrate: 45_000_000}
	hevcDV5    = &Video{Index: 0, Codec: "hevc", Profile: "Main 10", Level: 153, Width: 3840, Height: 2160, BitDepth: 10, HDR: "Dolby Vision", Bitrate: 20_000_000}
	av1HDR     = &Video{Index: 0, Codec: "av1", Profile: "Main", Level: 12, Width: 3840, Height: 2160, BitDepth: 10, HDR: "HDR10", Bitrate: 18_000_000}
	vp9        = &Video{Index: 0, Codec: "vp9", Profile: "Profile 0", Width: 1920, Height: 1080, BitDepth: 8, Bitrate: 3_000_000}
	mpeg4      = &Video{Index: 0, Codec: "mpeg4", Profile: "Advanced Simple Profile", Width: 720, Height: 400, BitDepth: 8, Bitrate: 1_200_000}
	mpeg2      = &Video{Index: 0, Codec: "mpeg2video", Profile: "Main", Width: 720, Height: 576, BitDepth: 8, Bitrate: 6_000_000}
	vc1        = &Video{Index: 0, Codec: "vc1", Profile: "Advanced", Width: 1920, Height: 1080, BitDepth: 8, Bitrate: 20_000_000}

	aacStereo = Audio{Index: 1, Codec: "aac", Channels: 2, Language: "eng", Default: true}
	aac51     = Audio{Index: 1, Codec: "aac", Channels: 6, Language: "eng", Default: true}
	ac351     = Audio{Index: 1, Codec: "ac3", Channels: 6, Language: "eng", Default: true}
	eac371    = Audio{Index: 1, Codec: "eac3", Channels: 8, Language: "eng", Default: true}
	dts51     = Audio{Index: 1, Codec: "dts", Channels: 6, Language: "eng", Default: true}
	truehd71  = Audio{Index: 1, Codec: "truehd", Channels: 8, Language: "eng", Default: true}
	flac2     = Audio{Index: 1, Codec: "flac", Channels: 2, Language: "jpn", Default: true}
	opus2     = Audio{Index: 1, Codec: "opus", Channels: 2, Language: "eng", Default: true}
	mp3       = Audio{Index: 1, Codec: "mp3", Channels: 2, Language: "eng", Default: true}
	mp2       = Audio{Index: 1, Codec: "mp2", Channels: 2, Language: "ger", Default: true}

	srtExt  = Subtitle{ID: "srt", Index: -1, Codec: "subrip", External: true, Language: "slk"}
	assEmb  = Subtitle{ID: "ass", Index: 3, Codec: "ass", Language: "eng"}
	pgsEmb  = Subtitle{ID: "pgs", Index: 4, Codec: "hdmv_pgs_subtitle", Language: "eng"}
	vobsub  = Subtitle{ID: "vob", Index: 2, Codec: "dvd_subtitle", Language: "eng"}
	defReq  = Request{AudioIndex: -1}
	srtReq  = Request{AudioIndex: -1, SubtitleID: "srt"}
	pgsReq  = Request{AudioIndex: -1, SubtitleID: "pgs"}
	lowRate = Request{AudioIndex: -1, MaxBitrate: 3_000_000}
)

func mbps(n int64) int64 { return n * 1_000_000 }

var fixtures = []fixture{
	{"mp4 h264 aac (web-optimised)", Source{Container: "mp4", Bitrate: mbps(9), Video: h264High41, Audio: []Audio{aacStereo}}, defReq},
	{"mp4 h264 aac with external srt", Source{Container: "mp4", Bitrate: mbps(9), Video: h264High41, Audio: []Audio{aacStereo}, Subtitles: []Subtitle{srtExt}}, srtReq},
	{"mkv h264 aac 5.1", Source{Container: "mkv", Bitrate: mbps(9), Video: h264High41, Audio: []Audio{aac51}}, defReq},
	{"mkv h264 ac3 5.1 (typical rip)", Source{Container: "mkv", Bitrate: mbps(10), Video: h264High41, Audio: []Audio{ac351}}, defReq},
	{"mkv h264 dts 5.1", Source{Container: "mkv", Bitrate: mbps(12), Video: h264High41, Audio: []Audio{dts51}}, defReq},
	{"mkv h264 two audio tracks, second chosen", Source{Container: "mkv", Bitrate: mbps(9), Video: h264High41,
		Audio: []Audio{aacStereo, {Index: 2, Codec: "aac", Channels: 2, Language: "slk"}}}, Request{AudioIndex: 2}},
	{"mp4 h264 two audio tracks, second chosen", Source{Container: "mp4", Bitrate: mbps(9), Video: h264High41,
		Audio: []Audio{aacStereo, {Index: 2, Codec: "aac", Channels: 2, Language: "slk"}}}, Request{AudioIndex: 2}},
	{"mkv h264 ass subtitles chosen", Source{Container: "mkv", Bitrate: mbps(9), Video: h264High41, Audio: []Audio{aacStereo}, Subtitles: []Subtitle{assEmb}},
		Request{AudioIndex: -1, SubtitleID: "ass"}},
	{"mkv h264 pgs subtitles chosen", Source{Container: "mkv", Bitrate: mbps(9), Video: h264High41, Audio: []Audio{ac351}, Subtitles: []Subtitle{pgsEmb}}, pgsReq},
	{"mp4 h264 4K level 5.1", Source{Container: "mp4", Bitrate: mbps(40), Video: h264High51, Audio: []Audio{aac51}}, defReq},
	{"mkv h264 Hi10P anime", Source{Container: "mkv", Bitrate: mbps(6), Video: h264Hi10, Audio: []Audio{flac2}, Subtitles: []Subtitle{assEmb}},
		Request{AudioIndex: -1, SubtitleID: "ass"}},
	{"mkv hevc 1080p SDR", Source{Container: "mkv", Bitrate: mbps(4), Video: hevcSDR, Audio: []Audio{eac371}}, defReq},
	{"mkv hevc 4K HDR10 truehd (UHD remux)", Source{Container: "mkv", Bitrate: mbps(55), Video: hevcHDR10, Audio: []Audio{truehd71}, Subtitles: []Subtitle{pgsEmb}}, defReq},
	{"mkv hevc 4K HDR10 with pgs chosen", Source{Container: "mkv", Bitrate: mbps(55), Video: hevcHDR10, Audio: []Audio{truehd71}, Subtitles: []Subtitle{pgsEmb}}, pgsReq},
	{"mp4 hevc Dolby Vision 8 eac3 (streaming rip)", Source{Container: "mp4", Bitrate: mbps(16), Video: hevcDV8, Audio: []Audio{eac371}}, defReq},
	{"mkv hevc Dolby Vision 5", Source{Container: "mkv", Bitrate: mbps(20), Video: hevcDV5, Audio: []Audio{eac371}}, defReq},
	{"mkv av1 HDR10 opus", Source{Container: "mkv", Bitrate: mbps(18), Video: av1HDR, Audio: []Audio{opus2}}, defReq},
	{"webm vp9 opus", Source{Container: "webm", Bitrate: mbps(3), Video: vp9, Audio: []Audio{opus2}}, defReq},
	{"avi mpeg4 mp3 (old DivX)", Source{Container: "avi", Bitrate: mbps(1), Video: mpeg4, Audio: []Audio{mp3}, Subtitles: []Subtitle{srtExt}}, srtReq},
	{"ts mpeg2 mp2 (DVB recording)", Source{Container: "ts", Bitrate: mbps(6), Video: mpeg2, Audio: []Audio{mp2}}, defReq},
	{"mkv vc1 dts (old Blu-ray)", Source{Container: "mkv", Bitrate: mbps(20), Video: vc1, Audio: []Audio{dts51}}, defReq},
	{"vob mpeg2 ac3 vobsub (DVD)", Source{Container: "mpeg", Bitrate: mbps(6), Video: mpeg2, Audio: []Audio{ac351}, Subtitles: []Subtitle{vobsub}},
		Request{AudioIndex: -1, SubtitleID: "vob"}},
	{"mp4 h264 aac over a 3 Mbit/s limit", Source{Container: "mp4", Bitrate: mbps(9), Video: h264High41, Audio: []Audio{aacStereo}}, lowRate},
	{"mp4 h264 aac, transcode forced", Source{Container: "mp4", Bitrate: mbps(9), Video: h264High41, Audio: []Audio{aacStereo}},
		Request{AudioIndex: -1, ForceTranscode: true}},
	{"m4a-like file without video", Source{Container: "mp4", Bitrate: 256_000, Audio: []Audio{aacStereo}}, defReq},
}

func describe(p Plan) string {
	var b strings.Builder
	b.WriteString(string(p.Method))
	if p.Video != nil {
		fmt.Fprintf(&b, " video=%s %dx%d %.1fM", p.Video.Codec, p.Video.Width, p.Video.Height, float64(p.Video.Bitrate)/1e6)
		if p.Video.ToneMap {
			b.WriteString(" tonemap")
		}
	} else if p.Method != Direct {
		b.WriteString(" video=copy")
	}
	if p.Method != Direct && p.Audio.Index >= 0 {
		if p.Audio.Copy {
			b.WriteString(" audio=copy")
		} else {
			fmt.Fprintf(&b, " audio=%s %dch", p.Audio.Codec, p.Audio.Channels)
		}
	}
	if p.Subtitle.Mode != "" {
		b.WriteString(" sub=" + p.Subtitle.Mode)
	}
	if len(p.Reasons) > 0 {
		b.WriteString(" [" + strings.Join(p.Reasons, ",") + "]")
	}
	return b.String()
}

// TestMatrix runs every fixture against every built-in profile. Run with
// -update after a deliberate change and review the diff of the golden file.
func TestMatrix(t *testing.T) {
	var b strings.Builder
	for _, f := range fixtures {
		fmt.Fprintf(&b, "%s\n", f.name)
		for _, key := range BuiltInKeys() {
			prof, _ := BuiltIn(key)
			fmt.Fprintf(&b, "  %-11s %s\n", key+":", describe(Decide(f.src, prof, f.req)))
		}
	}
	got := b.String()
	golden := filepath.Join("testdata", "matrix.golden")
	if *update {
		os.MkdirAll("testdata", 0o755)
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("decision matrix changed; run go test ./internal/playback/decision -update and review the diff\n%s", got)
	}
}

// Invariants that must hold for every fixture and profile.
func TestMatrixInvariants(t *testing.T) {
	for _, f := range fixtures {
		for _, key := range BuiltInKeys() {
			prof, _ := BuiltIn(key)
			p := Decide(f.src, prof, f.req)
			where := f.name + " / " + key
			if p.Method != Direct && len(p.Reasons) == 0 {
				t.Errorf("%s: %s without a reason", where, p.Method)
			}
			if p.Method == Direct && len(p.Reasons) > 0 {
				t.Errorf("%s: direct play with reasons %v", where, p.Reasons)
			}
			if p.Method == Transcode && f.src.Video != nil && p.Video == nil {
				t.Errorf("%s: transcode without a video target", where)
			}
			if p.Video != nil && (p.Video.Width%2 != 0 || p.Video.Height%2 != 0 || p.Video.Width > f.src.Video.Width) {
				t.Errorf("%s: bad target %+v", where, p.Video)
			}
			if p.Subtitle.Mode == SubBurn && p.Method != Transcode {
				t.Errorf("%s: burn-in without transcode", where)
			}
			if f.req.MaxBitrate > 0 && p.Video != nil && p.Video.Bitrate > f.req.MaxBitrate {
				t.Errorf("%s: %d over the limit", where, p.Video.Bitrate)
			}
			if !p.Audio.Copy && p.Audio.Index >= 0 && p.Audio.Codec != "aac" {
				t.Errorf("%s: audio %+v", where, p.Audio)
			}
		}
	}
}

func TestProfilesValidate(t *testing.T) {
	if len(BuiltInKeys()) < 5 {
		t.Fatal(BuiltInKeys())
	}
	bad := Profile{Name: "x", Containers: []string{"mp4"}, Video: map[string]VideoCaps{"hevc": {}}, Audio: map[string]AudioCaps{"aac": {}}}
	if bad.Validate() == nil {
		t.Fatal("a profile without H.264 must be refused")
	}
	bad = Profile{Name: "x", Containers: []string{"mp4\n"}, Video: map[string]VideoCaps{"h264": {}}, Audio: map[string]AudioCaps{"aac": {}}}
	if bad.Validate() == nil {
		t.Fatal("odd names must be refused")
	}
}
