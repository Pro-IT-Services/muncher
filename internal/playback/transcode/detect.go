package transcode

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"muncher/internal/playback/decision"
)

func init() {
	// CUDA numbers devices fastest first by default; PCI order is the order
	// device discovery uses, and stays the same between runs.
	if os.Getenv("CUDA_DEVICE_ORDER") == "" {
		os.Setenv("CUDA_DEVICE_ORDER", "PCI_BUS_ID")
	}
}

// speedSeconds is the length of the clip the speed test converts.
const speedSeconds = 12

// BackendStatus is what one way of using a device can do.
type BackendStatus struct {
	Backend Backend `json:"backend"`
	// Encode: it encodes H.264, which Muncher converts to.
	Encode bool `json:"encode"`
	// Encodes and Decode list codecs: h264, hevc, av1 (and hevc10 for
	// decoding 10-bit HEVC).
	Encodes map[string]bool `json:"encodes"`
	Decode  map[string]bool `json:"decode"`
	// ToneMap: HDR is turned into SDR on the device itself; Placebo: with
	// libplacebo on its Vulkan (which also handles Dolby Vision), not natively.
	ToneMap bool `json:"toneMap"`
	Placebo bool `json:"placebo,omitempty"`
	// FPS is how many 1080p frames a second it encodes to H.264.
	FPS   float64 `json:"fps,omitempty"`
	Error string  `json:"error,omitempty"`
}

// DeviceStatus is a device and what each way of using it can do.
type DeviceStatus struct {
	Device
	Results []BackendStatus `json:"results"`
}

// Detection is what works on this machine.
type Detection struct {
	FFmpeg  string         `json:"ffmpeg"`
	Version string         `json:"version"`
	Devices []DeviceStatus `json:"devices"`
	// SoftwareFPS is the processor's 1080p H.264 speed, for comparison.
	SoftwareFPS float64   `json:"softwareFps,omitempty"`
	TestedAt    time.Time `json:"testedAt"`
}

// Candidates lists the backends worth testing on this OS.
func Candidates() []Backend {
	switch runtime.GOOS {
	case "darwin":
		return []Backend{VideoToolbox}
	case "linux":
		return []Backend{NVENC, QSV, VAAPI, V4L2}
	case "windows":
		return []Backend{NVENC, QSV, AMF}
	}
	return nil
}

// Detect finds the graphics devices and tests each way of using them: a
// one-second test encode per codec, test decodes of short samples, HDR tone
// mapping and a speed test, so the answer reflects this GPU and driver, not
// just what FFmpeg was built with (an RTX 3090 decodes AV1 but cannot
// encode it).
func Detect(ctx context.Context, ffmpeg, tmp string) *Detection {
	return DetectDevices(ctx, ffmpeg, tmp, Discover(ctx, ffmpeg))
}

// DetectDevices tests the given devices.
func DetectDevices(ctx context.Context, ffmpeg, tmp string, devices []Device) *Detection {
	d := &Detection{FFmpeg: ffmpeg, TestedAt: time.Now().UTC(), Devices: []DeviceStatus{}}
	if out, err := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-version").Output(); err == nil {
		d.Version, _, _ = strings.Cut(string(out), "\n")
	}
	dir, err := os.MkdirTemp(tmp, "hwtest-")
	if err != nil {
		return d
	}
	defer os.RemoveAll(dir)
	samples := makeSamples(ctx, ffmpeg, dir)
	if fps, err := speedTest(ctx, ffmpeg, Hardware{Backend: Software}, samples["speed"]); err == nil {
		d.SoftwareFPS = fps
	}
	devices = append([]Device(nil), devices...)
	matchVulkan(devices, vulkanDevices(ctx, ffmpeg))
	for _, dev := range devices {
		ds := DeviceStatus{Device: dev, Results: []BackendStatus{}}
		for _, b := range dev.Backends {
			ds.Results = append(ds.Results, testBackend(ctx, ffmpeg, dev, b, samples, dir))
		}
		d.Devices = append(d.Devices, ds)
	}
	return d
}

// hardwareOf is how a device is used with a backend, given what it can do.
func hardwareOf(dev Device, r BackendStatus) Hardware {
	h := Hardware{Backend: r.Backend, Device: dev.Node, Index: dev.Index, D3D11: dev.Node == "" && runtime.GOOS == "windows",
		DeviceID: dev.ID, Name: dev.Name, Decode: r.Decode, ToneMap: r.ToneMap}
	if r.Placebo {
		h.VulkanDevice = dev.Vulkan
	}
	return h
}

func testBackend(ctx context.Context, ffmpeg string, dev Device, b Backend, samples map[string]string, dir string) BackendStatus {
	s := BackendStatus{Backend: b, Encodes: map[string]bool{}, Decode: map[string]bool{}}
	hw := hardwareOf(dev, s)
	for _, codec := range []string{"h264", "hevc", "av1"} {
		if encoderName(b, codec) == "" {
			continue
		}
		err := run(ctx, ffmpeg, encodeTest(hw, codec))
		if err == nil {
			s.Encodes[codec] = true
		} else if codec == "h264" {
			s.Error = err.Error()
		}
	}
	s.Encode = s.Encodes["h264"]
	if !s.Encode {
		return s
	}
	for codec, file := range samples {
		if codec == "hdr" || codec == "speed" {
			continue
		}
		if run(ctx, ffmpeg, decodeTest(hw, file, codec)) == nil {
			s.Decode[codec] = true
		}
	}
	if file, ok := samples["hdr"]; ok && s.Decode["hevc10"] {
		if args := toneMapTest(hw, file); args != nil && run(ctx, ffmpeg, args) == nil {
			s.ToneMap = true
		}
	}
	// Otherwise libplacebo on the device's Vulkan, tested with the very
	// command a stream would run.
	if file, ok := samples["hdr"]; ok && !s.ToneMap && dev.Vulkan != "" && (b == NVENC || b == AMF || b == VAAPI) {
		try := hw
		try.Decode, try.VulkanDevice = s.Decode, dev.Vulkan
		if err := placeboTest(ctx, ffmpeg, try, file, dir); err == nil {
			s.ToneMap, s.Placebo = true, true
		}
	}
	hw.Decode = s.Decode
	if fps, err := speedTest(ctx, ffmpeg, hw, samples["speed"]); err == nil {
		s.FPS = fps
	}
	return s
}

func run(ctx context.Context, ffmpeg string, args []string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if i := strings.LastIndex(msg, "\n"); i >= 0 && len(msg)-i < 300 {
			msg = msg[i+1:]
		}
		if len(msg) > 300 {
			msg = msg[:300]
		}
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%s", msg)
	}
	return nil
}

// encoderName is the FFmpeg encoder of a codec on a backend.
func encoderName(b Backend, codec string) string {
	switch b {
	case V4L2:
		if codec == "av1" {
			return ""
		}
		return codec + "_v4l2m2m"
	case Software:
		return map[string]string{"h264": "libx264", "hevc": "libx265", "av1": "libsvtav1"}[codec]
	case VideoToolbox:
		if codec == "av1" {
			return ""
		}
		return codec + "_videotoolbox"
	}
	return codec + "_" + string(b)
}

// uploadFilter turns system-memory test frames into what the encoder takes.
func uploadFilter(b Backend) string {
	switch b {
	case NVENC:
		return "format=yuv420p,hwupload_cuda"
	case QSV:
		return "format=nv12,hwupload=extra_hw_frames=64,format=qsv"
	case VAAPI:
		return "format=nv12,hwupload"
	case AMF:
		return "format=nv12"
	}
	return "format=yuv420p" // software, VideoToolbox, V4L2
}

func encodeTest(hw Hardware, codec string) []string {
	enc := encoderName(hw.Backend, codec)
	a := []string{"-hide_banner", "-nostdin", "-loglevel", "error"}
	a = append(a, hwInit(hw, false, false)...)
	a = append(a, "-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=30:duration=1")
	return append(a, "-vf", uploadFilter(hw.Backend), "-c:v", enc, "-f", "null", "-")
}

// speedTest converts a 1080p H.264 clip as a stream would (decoded on the
// device where it can be) and returns frames a second.
func speedTest(ctx context.Context, ffmpeg string, hw Hardware, sample string) (float64, error) {
	const frames = speedSeconds * 30
	if sample == "" {
		return 0, fmt.Errorf("no sample to convert")
	}
	decode := hw.Backend != Software && hw.Decode["h264"]
	a := []string{"-hide_banner", "-nostdin", "-loglevel", "error"}
	a = append(a, hwInit(hw, decode, false)...)
	a = append(a, "-i", sample)
	switch {
	case hw.Backend == Software:
		a = append(a, "-c:v", "libx264", "-preset", "veryfast")
	case decode && hw.Backend == AMF:
		a = append(a, "-vf", "hwdownload,format=nv12", "-c:v", encoderName(hw.Backend, "h264"))
	case decode:
		a = append(a, "-c:v", encoderName(hw.Backend, "h264")) // frames stay on the device
	default:
		a = append(a, "-vf", uploadFilter(hw.Backend), "-c:v", encoderName(hw.Backend, "h264"))
	}
	start := time.Now()
	if err := run(ctx, ffmpeg, append(a, "-f", "null", "-")); err != nil {
		return 0, err
	}
	took := time.Since(start).Seconds()
	if took <= 0 {
		return 0, fmt.Errorf("no time measured")
	}
	return float64(int(frames/took*10)) / 10, nil
}

// decodeTest fails unless frames really come out of the hardware decoder:
// FFmpeg silently falls back to software, which hwdownload rejects.
func decodeTest(hw Hardware, file, codec string) []string {
	tenBit := codec == "hevc10" || codec == "av1" // the AV1 sample is 10-bit
	if hw.Backend == V4L2 {
		// Its decoders give system-memory frames: the decoder failing is the test.
		name := map[string]string{"hevc10": "hevc"}[codec]
		if name == "" {
			name = codec
		}
		return []string{"-hide_banner", "-nostdin", "-loglevel", "error", "-c:v", name + "_v4l2m2m", "-i", file, "-f", "null", "-"}
	}
	if hw.Backend == VideoToolbox {
		a := []string{"-hide_banner", "-nostdin", "-loglevel", "error", "-hwaccel", "videotoolbox"}
		return append(append(a, hwDecoder(hw, &decision.Video{Codec: strings.TrimSuffix(codec, "10")})...), "-i", file, "-f", "null", "-")
	}
	a := []string{"-hide_banner", "-nostdin", "-loglevel", "error"}
	a = append(a, hwInit(hw, true, false)...)
	f := "nv12"
	if tenBit {
		f = "p010le"
	}
	a = append(a, hwDecoder(hw, &decision.Video{Codec: strings.TrimSuffix(codec, "10")})...)
	return append(a, "-i", file, "-vf", "hwdownload,format="+f, "-f", "null", "-")
}

// toneMapTest turns an HDR10 sample into SDR on the device; nil where
// Muncher tone maps on the processor (NVENC, AMF, VideoToolbox).
func toneMapTest(hw Hardware, file string) []string {
	var vf string
	switch hw.Backend {
	case VAAPI:
		vf = "tonemap_vaapi=format=nv12:t=bt709:m=bt709:p=bt709,hwdownload,format=nv12"
	case QSV:
		vf = "vpp_qsv=format=nv12:tonemap=1,hwdownload,format=nv12"
	default:
		return nil
	}
	a := []string{"-hide_banner", "-nostdin", "-loglevel", "error"}
	a = append(a, hwInit(hw, true, false)...)
	return append(a, "-i", file, "-vf", vf, "-f", "null", "-")
}

// makeSamples encodes tiny clips in software for the decode tests. Encoders
// missing from this FFmpeg build simply leave that codec untested.
func makeSamples(ctx context.Context, ffmpeg, dir string) map[string]string {
	out := map[string]string{}
	src := []string{"-hide_banner", "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25:duration=0.4"}
	long := []string{"-hide_banner", "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=30"}
	tries := []struct {
		key  string
		args []string
	}{
		{"h264", []string{"-c:v", "libx264", "-pix_fmt", "yuv420p"}},
		{"hevc", []string{"-c:v", "libx265", "-pix_fmt", "yuv420p", "-x265-params", "log-level=error"}},
		{"hevc10", []string{"-c:v", "libx265", "-pix_fmt", "yuv420p10le", "-x265-params", "log-level=error"}},
		{"av1", []string{"-c:v", "libsvtav1", "-pix_fmt", "yuv420p10le", "-svtav1-params", "preset=12"}},
		// Grain makes it as hard to compress as film; a test pattern alone
		// flatters the processor.
		{"speed", []string{"-t", strconv.Itoa(speedSeconds), "-vf", "noise=alls=12:allf=t", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p"}},
		{"hdr", []string{"-c:v", "libx265", "-pix_fmt", "yuv420p10le",
			"-x265-params", "log-level=error:colorprim=bt2020:transfer=smpte2084:colormatrix=bt2020nc:master-display=G(13250,34500)B(7500,3000)R(34000,16000)WP(15635,16450)L(10000000,1):max-cll=1000,400"}},
	}
	for _, t := range tries {
		file := filepath.Join(dir, t.key+".mp4")
		in := src
		if t.key == "speed" {
			in = long
		}
		args := append(append(append([]string{}, in...), t.args...), "-y", file)
		if run(ctx, ffmpeg, args) == nil {
			out[t.key] = file
		}
	}
	return out
}

// placeboTest converts the HDR sample to SDR the way a stream would, with
// libplacebo on the device's Vulkan: the whole command, so a driver or
// interop that does not work leaves tone mapping on the processor.
func placeboTest(ctx context.Context, ffmpeg string, hw Hardware, file, dir string) error {
	out := filepath.Join(dir, "placebo-"+string(hw.Backend)+"-"+hw.VulkanDevice)
	if err := os.MkdirAll(out, 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(out)
	src := decision.Source{Container: "mp4", Video: &decision.Video{Index: 0, Codec: "hevc", Width: 640, Height: 360, BitDepth: 10, HDR: "HDR10"}}
	plan := decision.Plan{Method: decision.Transcode, Video: &decision.VideoOut{Codec: "h264", Width: 640, Height: 360, Bitrate: 2_000_000, ToneMap: true},
		Audio: decision.AudioOut{Index: -1}}
	args := Args(Job{Input: file, Plan: plan, Src: src, OutDir: out}, hw)
	if !strings.Contains(strings.Join(args, " "), "libplacebo") {
		return fmt.Errorf("libplacebo not used")
	}
	return run(ctx, ffmpeg, args)
}
