package transcode

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// BackendStatus is the result of testing one hardware backend.
type BackendStatus struct {
	Backend Backend         `json:"backend"`
	Encode  bool            `json:"encode"`
	Decode  map[string]bool `json:"decode"` // h264, hevc, hevc10, av1
	Error   string          `json:"error,omitempty"`
}

// Detection is what works on this machine.
type Detection struct {
	FFmpeg   string          `json:"ffmpeg"`
	Version  string          `json:"version"`
	Backends []BackendStatus `json:"backends"`
	TestedAt time.Time       `json:"testedAt"`
}

// Hardware returns the settings for a backend, or software if it failed.
func (d *Detection) Hardware(b Backend, device string) Hardware {
	for _, s := range d.Backends {
		if s.Backend == b && s.Encode {
			return Hardware{Backend: b, Device: device, Decode: s.Decode}
		}
	}
	return Hardware{Backend: Software}
}

// Best is the preferred working backend: NVENC, Quick Sync, VA-API,
// VideoToolbox, then software.
func (d *Detection) Best(device string) Hardware {
	for _, b := range []Backend{NVENC, QSV, VAAPI, VideoToolbox} {
		if h := d.Hardware(b, device); h.Backend == b {
			return h
		}
	}
	return Hardware{Backend: Software}
}

// Candidates lists the backends worth testing on this OS.
func Candidates() []Backend {
	switch runtime.GOOS {
	case "darwin":
		return []Backend{VideoToolbox}
	case "linux":
		return []Backend{NVENC, QSV, VAAPI}
	case "windows":
		return []Backend{NVENC, QSV}
	}
	return nil
}

// Detect runs a one-second test encode on each backend, and test decodes of
// short samples, so the answer reflects this GPU and driver, not just what
// FFmpeg was built with (an RTX 3090 decodes AV1 but cannot encode it).
func Detect(ctx context.Context, ffmpeg, device, tmp string) *Detection {
	d := &Detection{FFmpeg: ffmpeg, TestedAt: time.Now().UTC()}
	if out, err := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-version").Output(); err == nil {
		d.Version, _, _ = strings.Cut(string(out), "\n")
	}
	dir, err := os.MkdirTemp(tmp, "hwtest-")
	if err != nil {
		d.Backends = append(d.Backends, BackendStatus{Backend: Software, Error: err.Error()})
		return d
	}
	defer os.RemoveAll(dir)
	samples := makeSamples(ctx, ffmpeg, dir)
	for _, b := range Candidates() {
		s := BackendStatus{Backend: b, Decode: map[string]bool{}}
		hw := Hardware{Backend: b, Device: device}
		if err := run(ctx, ffmpeg, encodeTest(hw)); err != nil {
			s.Error = err.Error()
		} else {
			s.Encode = true
			for codec, file := range samples {
				if run(ctx, ffmpeg, decodeTest(hw, file, codec == "hevc10")) == nil {
					s.Decode[codec] = true
				}
			}
		}
		d.Backends = append(d.Backends, s)
	}
	return d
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

func encodeTest(hw Hardware) []string {
	a := []string{"-hide_banner", "-nostdin", "-loglevel", "error"}
	a = append(a, hwInit(hw, false)...)
	a = append(a, "-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=30:duration=1")
	switch hw.Backend {
	case NVENC:
		a = append(a, "-vf", "format=yuv420p,hwupload_cuda", "-c:v", "h264_nvenc")
	case QSV:
		a = append(a, "-vf", "format=nv12,hwupload=extra_hw_frames=64,format=qsv", "-c:v", "h264_qsv")
	case VAAPI:
		a = append(a, "-vf", "format=nv12,hwupload", "-c:v", "h264_vaapi")
	case VideoToolbox:
		a = append(a, "-vf", "format=yuv420p", "-c:v", "h264_videotoolbox")
	}
	return append(a, "-f", "null", "-")
}

// decodeTest fails unless frames really come out of the hardware decoder:
// FFmpeg silently falls back to software, which hwdownload rejects.
func decodeTest(hw Hardware, file string, tenBit bool) []string {
	a := []string{"-hide_banner", "-nostdin", "-loglevel", "error"}
	a = append(a, hwInit(hw, true)...)
	f := "nv12"
	if tenBit {
		f = "p010le"
	}
	a = append(a, "-i", file, "-vf", "hwdownload,format="+f, "-f", "null", "-")
	if hw.Backend == VideoToolbox {
		return []string{"-hide_banner", "-nostdin", "-loglevel", "error", "-hwaccel", "videotoolbox", "-i", file, "-f", "null", "-"}
	}
	return a
}

// makeSamples encodes tiny clips in software for the decode tests. Encoders
// missing from this FFmpeg build simply leave that codec untested.
func makeSamples(ctx context.Context, ffmpeg, dir string) map[string]string {
	out := map[string]string{}
	src := []string{"-hide_banner", "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25:duration=0.4"}
	tries := []struct {
		key  string
		args []string
	}{
		{"h264", []string{"-c:v", "libx264", "-pix_fmt", "yuv420p"}},
		{"hevc", []string{"-c:v", "libx265", "-pix_fmt", "yuv420p", "-x265-params", "log-level=error"}},
		{"hevc10", []string{"-c:v", "libx265", "-pix_fmt", "yuv420p10le", "-x265-params", "log-level=error"}},
		{"av1", []string{"-c:v", "libsvtav1", "-pix_fmt", "yuv420p10le", "-svtav1-params", "preset=12"}},
	}
	for _, t := range tries {
		file := filepath.Join(dir, t.key+".mp4")
		args := append(append(append([]string{}, src...), t.args...), "-y", file)
		if run(ctx, ffmpeg, args) == nil {
			out[t.key] = file
		}
	}
	return out
}
