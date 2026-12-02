package transcode

import (
	"strings"
	"testing"

	"muncher/internal/playback/decision"
)

// A machine with a card (fast, no AV1 decoding) and built-in graphics
// (slower, decodes AV1), plus a device whose test failed.
func machine() *Detection {
	return &Detection{Devices: []DeviceStatus{
		{Device: Device{ID: "dri:renderD128", Name: "Intel UHD 770", Vendor: "intel", BuiltIn: true, Node: "/dev/dri/renderD128", Backends: []Backend{QSV, VAAPI}},
			Results: []BackendStatus{
				{Backend: QSV, Encode: true, Decode: map[string]bool{"h264": true, "hevc": true, "hevc10": true, "av1": true}, FPS: 300},
				{Backend: VAAPI, Encode: true, Decode: map[string]bool{"h264": true, "hevc": true}, FPS: 250},
			}},
		{Device: Device{ID: "nvidia:0000:01:00.0", Name: "RTX 2070", Vendor: "nvidia", Backends: []Backend{NVENC}},
			Results: []BackendStatus{{Backend: NVENC, Encode: true, Decode: map[string]bool{"h264": true, "hevc": true, "hevc10": true}, FPS: 600}}},
		{Device: Device{ID: "dri:renderD129", Name: "Broken", Vendor: "amd", Node: "/dev/dri/renderD129", Backends: []Backend{VAAPI}},
			Results: []BackendStatus{{Backend: VAAPI, Encode: false, Error: "no driver"}}},
	}}
}

func ids(hs []Hardware) []string {
	out := make([]string, len(hs))
	for i, h := range hs {
		out[i] = h.DeviceID + "/" + string(h.Backend)
		if h.Backend == Software {
			out[i] = "software"
		}
	}
	return out
}

func same(t *testing.T, what string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: got %v, want %v", what, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s: got %v, want %v", what, got, want)
		}
	}
}

func TestOptionsOrder(t *testing.T) {
	d := machine()
	// Automatic: the card first, then built-in graphics; failed devices never.
	same(t, "auto", ids(d.Options(Policy{Backend: "auto"})),
		[]string{"nvidia:0000:01:00.0/nvenc", "dri:renderD128/qsv", "dri:renderD128/vaapi"})
	// The admin's order wins; devices not in it follow automatically.
	same(t, "ordered", ids(d.Options(Policy{Backend: "auto", Order: []string{"dri:renderD128"}})),
		[]string{"dri:renderD128/qsv", "dri:renderD128/vaapi", "nvidia:0000:01:00.0/nvenc"})
	same(t, "card off", ids(d.Options(Policy{Backend: "auto", Off: map[string]bool{"nvidia:0000:01:00.0": true}})),
		[]string{"dri:renderD128/qsv", "dri:renderD128/vaapi"})
	same(t, "only vaapi", ids(d.Options(Policy{Backend: "vaapi"})), []string{"dri:renderD128/vaapi"})
	if got := d.Options(Policy{Backend: "none"}); len(got) != 0 {
		t.Fatalf("none: %v", ids(got))
	}
	var nothing *Detection
	if got := nothing.Options(Policy{Backend: "auto"}); len(got) != 0 {
		t.Fatal("options before detection")
	}
	// The card keeps its device number and name.
	h := d.Options(Policy{Backend: "auto"})[0]
	if h.Name != "RTX 2070" || h.Index != 0 || h.Device != "" {
		t.Fatalf("hardware: %+v", h)
	}
}

func TestPickPerSource(t *testing.T) {
	d := machine()
	p := Policy{Backend: "auto", Limit: map[string]int{}}
	opts := d.Options(p)
	h264 := &decision.Video{Codec: "h264", BitDepth: 8}
	av1 := &decision.Video{Codec: "av1", BitDepth: 10}
	vp9 := &decision.Video{Codec: "vp9", BitDepth: 8}

	same(t, "h264: the card", ids(Pick(opts, h264, p, nil)),
		[]string{"nvidia:0000:01:00.0/nvenc", "dri:renderD128/qsv", "dri:renderD128/vaapi", "software"})
	// The card cannot decode AV1: built-in graphics does both; the card still
	// encodes if built-in graphics fails.
	same(t, "av1: built-in first", ids(Pick(opts, av1, p, nil)),
		[]string{"dri:renderD128/qsv", "nvidia:0000:01:00.0/nvenc", "dri:renderD128/vaapi", "software"})
	// Nothing decodes VP9: the processor decodes, the card encodes.
	same(t, "vp9: encode only", ids(Pick(opts, vp9, p, nil)),
		[]string{"nvidia:0000:01:00.0/nvenc", "dri:renderD128/qsv", "dri:renderD128/vaapi", "software"})

	// A full card passes new streams on.
	p.Limit["nvidia:0000:01:00.0"] = 2
	using := func(id string) int { return map[string]int{"nvidia:0000:01:00.0": 2}[id] }
	same(t, "card full", ids(Pick(opts, h264, p, using)),
		[]string{"dri:renderD128/qsv", "dri:renderD128/vaapi", "software"})
	// No hardware: the processor.
	same(t, "none", ids(Pick(nil, h264, p, nil)), []string{"software"})
}

func TestRankedFastestFirst(t *testing.T) {
	d := &Detection{Devices: []DeviceStatus{
		{Device: Device{ID: "a", Vendor: "amd"}, Results: []BackendStatus{{Backend: VAAPI, Encode: true, FPS: 200}}},
		{Device: Device{ID: "b", Vendor: "nvidia"}, Results: []BackendStatus{{Backend: NVENC, Encode: true, FPS: 500}}},
		{Device: Device{ID: "c", Vendor: "intel", BuiltIn: true}, Results: []BackendStatus{{Backend: QSV, Encode: true, FPS: 900}}},
	}}
	var got []string
	for _, r := range d.Ranked(nil) {
		got = append(got, r.ID)
	}
	same(t, "ranked", got, []string{"b", "a", "c"})
}

func TestHardwareArgsUseTheDevice(t *testing.T) {
	second := Hardware{Backend: NVENC, Index: 1}
	if a := hwInit(second, false, false); a[1] != "cuda=cu:1" {
		t.Fatalf("NVENC on the second card: %v", a)
	}
	win := Hardware{Backend: QSV, Index: 2, D3D11: true}
	if a := hwInit(win, false, false); a[1] != "d3d11va=dx:2" || a[3] != "qsv=qs@dx" {
		t.Fatalf("Quick Sync on Windows adapter 2: %v", a)
	}
	amf := Hardware{Backend: AMF, Index: 1}
	if a := hwInit(amf, true, false); a[1] != "d3d11va=dx:1" {
		t.Fatalf("AMF on adapter 1: %v", a)
	}
}

// AV1 decoded on the GPU needs FFmpeg's own AV1 decoder: dav1d, picked
// first otherwise, never uses the GPU.
func TestAV1DecodesOnTheGPU(t *testing.T) {
	chrome, _ := decision.BuiltIn("chrome")
	src := decision.Source{Container: "mkv", Video: &decision.Video{Index: 0, Codec: "av1", Width: 3840, Height: 2160, BitDepth: 10},
		Audio: []decision.Audio{{Index: 1, Codec: "opus", Channels: 2, Default: true}}}
	plan := decision.Decide(src, chrome, decision.Request{AudioIndex: -1, ForceTranscode: true, MaxWidth: 1920})
	args := Args(Job{Input: "/media/in.mkv", Plan: plan, Src: src, OutDir: "/tmp/s"}, Hardware{Backend: NVENC, Decode: map[string]bool{"av1": true}})
	joined := " " + strings.Join(args, " ") + " "
	if !strings.Contains(joined, " -c:v av1 ") || strings.Index(joined, " -c:v av1 ") > strings.Index(joined, " -i ") {
		t.Fatalf("no AV1 decoder before the input: %s", joined)
	}
	// Decoded on the processor: dav1d is fine.
	args = Args(Job{Input: "/media/in.mkv", Plan: plan, Src: src, OutDir: "/tmp/s"}, Hardware{Backend: NVENC})
	if strings.Contains(strings.Join(args, " "), "-c:v av1") {
		t.Fatalf("AV1 decoder forced without GPU decoding: %v", args)
	}
}
