package decision

import (
	"slices"
	"testing"
)

func ceilingPlan(t *testing.T, v *Video, bitrate int64, req Request) Plan {
	t.Helper()
	prof, ok := BuiltIn("chrome")
	if !ok {
		t.Fatal("no chrome profile")
	}
	return Decide(Source{Container: "mp4", Bitrate: bitrate, Video: v, Audio: []Audio{aacStereo}}, prof, req)
}

func TestCeilingHoldsWhateverTheClientAsks(t *testing.T) {
	// A 1080p file at 9 Mbit/s plays directly without a ceiling.
	if p := ceilingPlan(t, h264High41, mbps(9), defReq); p.Method != Direct {
		t.Fatalf("no ceiling: %s %v", p.Method, p.Reasons)
	}
	// Under a 720p ceiling the client's wishes (original, or far more) do not matter.
	for name, req := range map[string]Request{
		"original":      {AudioIndex: -1, Ceiling: "720p"},
		"huge limit":    {AudioIndex: -1, Ceiling: "720p", MaxBitrate: mbps(500), MaxWidth: 7680},
		"wider than it": {AudioIndex: -1, Ceiling: "720p", MaxWidth: 1920},
	} {
		p := ceilingPlan(t, h264High41, mbps(9), req)
		if p.Method != Transcode || p.Video == nil || p.Video.Width > 1280 || p.Video.Bitrate > 4_500_000 {
			t.Fatalf("%s: %s %v %+v", name, p.Method, p.Reasons, p.Video)
		}
		if !slices.Contains(p.Reasons, ReasonBitrate) {
			t.Fatalf("%s: reasons %v", name, p.Reasons)
		}
	}
	// The client may always ask for less than the ceiling.
	p := ceilingPlan(t, h264High41, mbps(9), Request{AudioIndex: -1, Ceiling: "1080p", MaxBitrate: 1_100_000, MaxWidth: 854})
	if p.Method != Transcode || p.Video.Width > 854 {
		t.Fatalf("lower than the ceiling: %s %+v", p.Method, p.Video)
	}
}

func TestCeilingOnPictureSizeAlone(t *testing.T) {
	// A small-bitrate 4K file: the bit rate is fine, the picture is too big.
	small4k := &Video{Index: 0, Codec: "h264", Profile: "High", Level: 51, Width: 3840, Height: 2160, BitDepth: 8, Bitrate: mbps(8)}
	p := ceilingPlan(t, small4k, mbps(8), Request{AudioIndex: -1, Ceiling: "1080p"})
	if p.Method != Transcode || !slices.Contains(p.Reasons, ReasonResolution) || p.Video.Width > 1920 {
		t.Fatalf("%s %v %+v", p.Method, p.Reasons, p.Video)
	}
	// Within the ceiling nothing changes.
	if p := ceilingPlan(t, h264High41, mbps(8), Request{AudioIndex: -1, Ceiling: "1080p"}); p.Method != Direct {
		t.Fatalf("1080p under a 1080p ceiling: %s %v", p.Method, p.Reasons)
	}
}

func TestCeilingOriginalAndUnknown(t *testing.T) {
	if p := ceilingPlan(t, h264High41, mbps(9), Request{AudioIndex: -1, Ceiling: Original}); p.Method != Direct {
		t.Fatalf("original ceiling limits nothing: %s", p.Method)
	}
	// A setting nobody recognises is read as the strictest, never as none.
	p := ceilingPlan(t, h264High41, mbps(9), Request{AudioIndex: -1, Ceiling: "bogus"})
	if p.Method != Transcode || p.Video.Width > 854 {
		t.Fatalf("unknown ceiling: %s %+v", p.Method, p.Video)
	}
}

func TestCeilingWithUnknownBitrate(t *testing.T) {
	// No bit rate in the probe: it cannot be shown to be under the ceiling.
	if p := ceilingPlan(t, h264High41, 0, defReq); p.Method != Direct {
		t.Fatalf("no ceiling: %s", p.Method)
	}
	p := ceilingPlan(t, h264High41, 0, Request{AudioIndex: -1, Ceiling: "1080p"})
	if p.Method != Transcode || !slices.Contains(p.Reasons, ReasonBitrate) {
		t.Fatalf("unknown bit rate under a ceiling: %s %v", p.Method, p.Reasons)
	}
	if !OverCeiling(Source{Container: "mp4", Video: h264High41}, "1080p") || OverCeiling(Source{Container: "mp4", Video: h264High41}, "") {
		t.Fatal("OverCeiling with unknown bit rate")
	}
	if OverCeiling(Source{Container: "mp3", Audio: []Audio{aacStereo}}, "480p") {
		t.Fatal("audio only is not limited")
	}
}

func TestLevelOrder(t *testing.T) {
	if !ValidLevel("") || !ValidLevel("720p") || ValidLevel("4k") {
		t.Fatal("ValidLevel")
	}
	if !Exceeds("1080p", "720p") || Exceeds("720p", "1080p") || !Exceeds(Original, "480p") || Exceeds("", Original) {
		t.Fatal("Exceeds")
	}
	if Lower("1080p", "480p") != "480p" || Lower("", "720p") != "720p" || Lower("720p", "") != "720p" || Lower(Original, "1080p") != "1080p" {
		t.Fatal("Lower")
	}
}
