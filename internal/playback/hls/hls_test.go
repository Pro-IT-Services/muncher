package hls

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"muncher/internal/playback/decision"
	"muncher/internal/playback/transcode"
)

func tools(t *testing.T) (ffmpeg, ffprobe string) {
	t.Helper()
	var err error
	if ffmpeg, err = exec.LookPath("ffmpeg"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("ffmpeg is required in CI")
		}
		t.Skip("no ffmpeg")
	}
	if ffprobe, err = exec.LookPath("ffprobe"); err != nil {
		t.Skip("no ffprobe")
	}
	return
}

func ff(t *testing.T, ffmpeg string, args ...string) {
	t.Helper()
	out, err := exec.Command(ffmpeg, append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg %v: %v\n%s", args, err, out)
	}
}

// clip makes a 40 s H.264 + AC-3 Matroska file with irregular keyframes
// (scene cuts in testsrc2 plus a short maximum interval) and B-frames, as
// films have: with them FFmpeg seeks a little before the time asked.
func clip(t *testing.T, ffmpeg string) string {
	p := filepath.Join(t.TempDir(), "clip.mkv")
	ff(t, ffmpeg, "-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25:duration=40",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=40:sample_rate=48000",
		"-c:v", "libx264", "-preset", "ultrafast", "-x264-params", "keyint=90:min-keyint=10:scenecut=60:bframes=3",
		"-force_key_frames", "expr:eq(n,37)+eq(n,301)+eq(n,302)+eq(n,611)",
		"-c:a", "ac3", "-ac", "2", p)
	return p
}

// tfdt returns the decode time, in seconds, of each track's first sample in
// an fMP4 fragment, using the timescales from the init segment.
func tfdt(t *testing.T, initPath, chunkPath string) map[uint32]float64 {
	t.Helper()
	scales := map[uint32]uint32{}
	init, _ := os.ReadFile(initPath)
	var trackID uint32
	walk(init, func(typ string, body []byte) bool {
		switch typ {
		case "tkhd":
			if body[0] == 1 {
				trackID = binary.BigEndian.Uint32(body[20:])
			} else {
				trackID = binary.BigEndian.Uint32(body[12:])
			}
		case "mdhd":
			if body[0] == 1 {
				scales[trackID] = binary.BigEndian.Uint32(body[20:])
			} else {
				scales[trackID] = binary.BigEndian.Uint32(body[12:])
			}
		}
		return typ == "moov" || typ == "trak" || typ == "mdia"
	})
	out := map[uint32]float64{}
	data, _ := os.ReadFile(chunkPath)
	walk(data, func(typ string, body []byte) bool {
		switch typ {
		case "tfhd":
			trackID = binary.BigEndian.Uint32(body[4:])
		case "tfdt":
			var v uint64
			if body[0] == 1 {
				v = binary.BigEndian.Uint64(body[4:])
			} else {
				v = uint64(binary.BigEndian.Uint32(body[4:]))
			}
			if _, seen := out[trackID]; !seen && scales[trackID] > 0 {
				out[trackID] = float64(v) / float64(scales[trackID])
			}
		}
		return typ == "moof" || typ == "traf"
	})
	return out
}

func walk(b []byte, f func(typ string, body []byte) bool) {
	for len(b) >= 8 {
		size := int(binary.BigEndian.Uint32(b))
		typ := string(b[4:8])
		hdr := 8
		if size == 1 && len(b) >= 16 {
			size, hdr = int(binary.BigEndian.Uint64(b[8:])), 16
		}
		if size < hdr || size > len(b) {
			return
		}
		if f(typ, b[hdr:size]) {
			walk(b[hdr:size], f)
		}
		b = b[size:]
	}
}

func manager(t *testing.T, ffmpeg string) *Manager {
	m := &Manager{FFmpeg: ffmpeg, Root: t.TempDir(), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx, cancel := context.WithCancel(context.Background())
	go m.Run(ctx)
	t.Cleanup(cancel)
	return m
}

func src(path string, t *testing.T, ffprobe string) decision.Source {
	// A minimal source description; the real one comes from the scanner.
	return decision.Source{Container: "mkv",
		Video: &decision.Video{Index: 0, Codec: "h264", Profile: "High", Level: 30, Width: 640, Height: 360, BitDepth: 8},
		Audio: []decision.Audio{{Index: 1, Codec: "ac3", Channels: 2, Default: true}}}
}

// checkChunk asserts the video of chunk n starts where the playlist says.
func checkChunk(t *testing.T, s *Session, n int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	p, err := s.Chunk(ctx, n)
	if err != nil {
		t.Fatalf("chunk %d: %v", n, err)
	}
	init, err := s.Init(ctx)
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	times := tfdt(t, init, p)
	want := s.Chunks[n].Start + transcode.TimestampOffset
	if v, ok := times[1]; !ok || math.Abs(v-want) > 0.1 {
		t.Fatalf("chunk %d: video starts at %v, playlist says %.3f (all tracks %v)", n, v, s.Chunks[n].Start, times)
	}
	if a, ok := times[2]; ok && math.Abs(a-want) > 0.15 {
		t.Fatalf("chunk %d: audio starts at %v, playlist says %.3f", n, a, s.Chunks[n].Start)
	}
}

func TestRemuxChunksAlignAfterSeek(t *testing.T) {
	ffmpeg, ffprobe := tools(t)
	in := clip(t, ffmpeg)
	ix, err := LoadIndex(context.Background(), ffprobe, t.TempDir(), "f1", in)
	if err != nil {
		t.Fatal(err)
	}
	if len(ix.Keyframes) < 5 || math.Abs(ix.Duration-40) > 0.5 {
		t.Fatalf("index: %d keyframes, %.2f s", len(ix.Keyframes), ix.Duration)
	}
	chrome, _ := decision.BuiltIn("chrome")
	source := src(in, t, ffprobe)
	plan := decision.Decide(source, chrome, decision.Request{AudioIndex: -1})
	if plan.Method != decision.Remux {
		t.Fatalf("expected a remux, got %v", plan.Method)
	}
	m := manager(t, ffmpeg)
	s, err := m.Start(Params{Input: in, Plan: plan, Src: source, Duration: ix.Duration, Index: ix})
	if err != nil {
		t.Fatal(err)
	}
	last := len(s.Chunks) - 1
	checkChunk(t, s, 0)
	checkChunk(t, s, 1)
	checkChunk(t, s, last-1) // far ahead: FFmpeg restarts there
	checkChunk(t, s, last)
	checkChunk(t, s, last/2) // and back
	if pl := string(s.Playlist()); !strings.Contains(pl, "#EXT-X-ENDLIST") || strings.Count(pl, "#EXTINF") != len(s.Chunks) {
		t.Fatalf("playlist:\n%s", pl)
	}
	var total float64
	for _, c := range s.Chunks {
		total += c.Duration
	}
	if math.Abs(total+s.Chunks[0].Start-ix.Duration) > 0.1 {
		t.Fatalf("chunks cover %.2f of %.2f s", total, ix.Duration)
	}
	m.Stop(s.ID)
	if _, err := os.Stat(s.Dir); !os.IsNotExist(err) {
		t.Fatal("session files left behind")
	}
}

func transcodeTest(t *testing.T, hw transcode.Hardware) {
	ffmpeg, ffprobe := tools(t)
	in := clip(t, ffmpeg)
	chrome, _ := decision.BuiltIn("chrome")
	source := src(in, t, ffprobe)
	plan := decision.Decide(source, chrome, decision.Request{AudioIndex: -1, ForceTranscode: true})
	m := manager(t, ffmpeg)
	s, err := m.Start(Params{Input: in, Plan: plan, Src: source, Duration: 40, StartAt: 19, Hardware: hw})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Chunks) != 7 {
		t.Fatalf("%d chunks", len(s.Chunks))
	}
	checkChunk(t, s, 3) // where playback started
	checkChunk(t, s, 4)
	checkChunk(t, s, 0) // seek back: restart
	checkChunk(t, s, 6) // seek to the end: restart
	info := s.Info()
	if info.FellBack != "" {
		t.Fatalf("fell back to software: %s", info.FellBack)
	}
	if info.Backend != string(hw.Backend) {
		t.Fatalf("backend %s", info.Backend)
	}
}

func TestTranscodeSoftwareChunksAlign(t *testing.T) {
	transcodeTest(t, transcode.Hardware{Backend: transcode.Software})
}

func TestTranscodeNVENCChunksAlign(t *testing.T) {
	ffmpeg, _ := tools(t)
	d := transcode.Detect(context.Background(), ffmpeg, t.TempDir())
	hw := d.Hardware(transcode.NVENC)
	if hw.Backend != transcode.NVENC {
		t.Skip("no working NVENC here")
	}
	transcodeTest(t, hw)
}

// A broken hardware setup must not break playback: the session falls back
// to software and says why.
func TestHardwareFailureFallsBack(t *testing.T) {
	ffmpeg, ffprobe := tools(t)
	in := clip(t, ffmpeg)
	chrome, _ := decision.BuiltIn("chrome")
	source := src(in, t, ffprobe)
	plan := decision.Decide(source, chrome, decision.Request{AudioIndex: -1, ForceTranscode: true})
	m := manager(t, ffmpeg)
	bogus := transcode.Hardware{Backend: transcode.VAAPI, Device: "/nonexistent/renderD999", Decode: map[string]bool{"h264": true}}
	s, err := m.Start(Params{Input: in, Plan: plan, Src: source, Duration: 40, Hardware: bogus})
	if err != nil {
		t.Fatal(err)
	}
	checkChunk(t, s, 0)
	if info := s.Info(); info.Backend != "software" || info.FellBack == "" {
		t.Fatalf("expected a software fallback: %+v", info)
	}
}

// A failing device hands the stream to the next one in line, and that one's
// failure to the next: here two broken devices, then the processor.
func TestHardwareFailureTriesTheNextDevice(t *testing.T) {
	ffmpeg, ffprobe := tools(t)
	in := clip(t, ffmpeg)
	chrome, _ := decision.BuiltIn("chrome")
	source := src(in, t, ffprobe)
	plan := decision.Decide(source, chrome, decision.Request{AudioIndex: -1, ForceTranscode: true})
	m := manager(t, ffmpeg)
	first := transcode.Hardware{Backend: transcode.VAAPI, Device: "/nonexistent/renderD998", DeviceID: "dri:renderD998", Name: "Card"}
	second := transcode.Hardware{Backend: transcode.QSV, Device: "/nonexistent/renderD999", DeviceID: "dri:renderD999", Name: "Built-in"}
	s, err := m.Start(Params{Input: in, Plan: plan, Src: source, Duration: 40, Hardware: first,
		Fallbacks: []transcode.Hardware{second, {Backend: transcode.Software}}})
	if err != nil {
		t.Fatal(err)
	}
	if n := m.Using("dri:renderD998"); n != 1 {
		t.Fatalf("streams on the first device: %d", n)
	}
	checkChunk(t, s, 0)
	info := s.Info()
	if info.Backend != "software" || !strings.Contains(info.FellBack, "Built-in") {
		t.Fatalf("expected the processor after both devices: %+v", info)
	}
	if n := m.Using("dri:renderD998"); n != 0 {
		t.Fatalf("the failed device still counts the stream: %d", n)
	}
}

func TestTranscodeLimit(t *testing.T) {
	ffmpeg, ffprobe := tools(t)
	in := clip(t, ffmpeg)
	chrome, _ := decision.BuiltIn("chrome")
	source := src(in, t, ffprobe)
	plan := decision.Decide(source, chrome, decision.Request{AudioIndex: -1, ForceTranscode: true})
	m := manager(t, ffmpeg)
	m.MaxTranscodes = 1
	s, err := m.Start(Params{Input: in, Plan: plan, Src: source, Duration: 40})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start(Params{Input: in, Plan: plan, Src: source, Duration: 40}); err != ErrBusy {
		t.Fatalf("second transcode: %v", err)
	}
	m.Stop(s.ID)
	if _, err := m.Start(Params{Input: in, Plan: plan, Src: source, Duration: 40}); err != nil {
		t.Fatalf("after stopping: %v", err)
	}
}

func TestIdleSessionsStopAndGo(t *testing.T) {
	ffmpeg, ffprobe := tools(t)
	in := clip(t, ffmpeg)
	chrome, _ := decision.BuiltIn("chrome")
	source := src(in, t, ffprobe)
	plan := decision.Decide(source, chrome, decision.Request{AudioIndex: -1, ForceTranscode: true})
	m := &Manager{FFmpeg: ffmpeg, Root: t.TempDir(), StopIdle: 200 * time.Millisecond, RemoveIdle: 400 * time.Millisecond}
	m.defaults()
	s, err := m.Start(Params{Input: in, Plan: plan, Src: source, Duration: 40})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	m.tick()
	if m.Get(s.ID) != nil {
		t.Fatal("idle session not removed")
	}
	if _, err := os.Stat(s.Dir); !os.IsNotExist(err) {
		t.Fatal("idle session files left")
	}
}

func TestCodecsStrings(t *testing.T) {
	plan := decision.Plan{Video: &decision.VideoOut{Codec: "h264", Width: 1920, Height: 1080}, Audio: decision.AudioOut{Index: 1, Codec: "aac"}}
	if c := Codecs(plan, decision.Source{}); c != "avc1.640029,mp4a.40.2" {
		t.Fatal(c)
	}
	src := decision.Source{Video: &decision.Video{Codec: "hevc", Profile: "Main 10", Level: 153}}
	if c := Codecs(decision.Plan{Audio: decision.AudioOut{Index: 1, Codec: "eac3"}}, src); c != "hvc1.2.4.L153.B0,ec-3" {
		t.Fatal(c)
	}
	src.Video.Codec = "av1"
	if c := Codecs(decision.Plan{Audio: decision.AudioOut{Index: -1}}, src); c != "" {
		t.Fatal("unknown codecs must be left out", c)
	}
}

func TestMasterSaysNoClosedCaptions(t *testing.T) {
	plan := decision.Plan{Video: &decision.VideoOut{Codec: "h264", Width: 1920, Height: 1080, Bitrate: 4_000_000}, Audio: decision.AudioOut{Index: 1, Codec: "aac", Bitrate: 128_000}}
	m := string((&Session{Params: Params{Plan: plan}}).Master())
	want := `#EXT-X-STREAM-INF:BANDWIDTH=4128000,RESOLUTION=1920x1080,CODECS="avc1.640029,mp4a.40.2",CLOSED-CAPTIONS=NONE` + "\nmain.m3u8\n"
	if !strings.HasSuffix(m, want) {
		t.Fatal(m)
	}
}

// pgs writes a minimal Blu-ray subtitle: a white bar from 0.5 s to 10 s.
func pgs(t *testing.T, path string) {
	var b []byte
	seg := func(pts uint32, typ byte, data []byte) {
		h := make([]byte, 13)
		h[0], h[1] = 'P', 'G'
		binary.BigEndian.PutUint32(h[2:], pts)
		h[10] = typ
		binary.BigEndian.PutUint16(h[11:], uint16(len(data)))
		b = append(append(b, h...), data...)
	}
	u16 := func(v int) []byte { return []byte{byte(v >> 8), byte(v)} }
	cat := func(parts ...[]byte) []byte {
		var o []byte
		for _, p := range parts {
			o = append(o, p...)
		}
		return o
	}
	const w, h = 200, 50
	window := cat([]byte{1, 0}, u16(100), u16(600), u16(w), u16(h))
	var rle []byte
	for y := 0; y < h; y++ {
		rle = append(rle, 0x00, 0xC0|byte(w>>8), byte(w&0xFF), 1, 0x00, 0x00)
	}
	on := uint32(45000) // 0.5 s at 90 kHz
	seg(on, 0x16, cat(u16(1280), u16(720), []byte{0x10}, u16(0), []byte{0x80, 0, 0, 1}, u16(0), []byte{0, 0}, u16(100), u16(600)))
	seg(on, 0x17, window)
	seg(on, 0x14, []byte{0, 0, 1, 235, 128, 128, 255})
	n := len(rle) + 4
	seg(on, 0x15, cat(u16(0), []byte{0, 0xC0, byte(n >> 16), byte(n >> 8), byte(n)}, u16(w), u16(h), rle))
	seg(on, 0x80, nil)
	off := uint32(900000) // 10 s
	seg(off, 0x16, cat(u16(1280), u16(720), []byte{0x10}, u16(1), []byte{0x00, 0, 0, 0}))
	seg(off, 0x17, window)
	seg(off, 0x80, nil)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// hdrClip: 10-bit HEVC tagged HDR10, with a Blu-ray (picture) subtitle.
func hdrClip(t *testing.T, ffmpeg string) string {
	dir := t.TempDir()
	sup := filepath.Join(dir, "s.sup")
	pgs(t, sup)
	p := filepath.Join(dir, "hdr.mkv")
	ff(t, ffmpeg, "-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=24:duration=12",
		"-f", "lavfi", "-i", "sine=frequency=330:duration=12", "-i", sup,
		"-map", "0", "-map", "1", "-map", "2",
		"-c:v", "libx265", "-preset", "ultrafast", "-pix_fmt", "yuv420p10le",
		"-x265-params", "log-level=error:colorprim=bt2020:transfer=smpte2084:colormatrix=bt2020nc",
		"-color_primaries", "bt2020", "-color_trc", "smpte2084", "-colorspace", "bt2020nc",
		"-c:a", "eac3", "-c:s", "copy", p)
	return p
}

func hdrTest(t *testing.T, hw transcode.Hardware) {
	ffmpeg, ffprobe := tools(t)
	in := hdrClip(t, ffmpeg)
	source := decision.Source{Container: "mkv",
		Video:     &decision.Video{Index: 0, Codec: "hevc", Profile: "Main 10", Level: 93, Width: 1280, Height: 720, BitDepth: 10, HDR: "HDR10"},
		Audio:     []decision.Audio{{Index: 1, Codec: "eac3", Channels: 2, Default: true}},
		Subtitles: []decision.Subtitle{{ID: "pgs", Index: 2, Codec: "hdmv_pgs_subtitle"}}}
	chrome, _ := decision.BuiltIn("chrome")
	plan := decision.Decide(source, chrome, decision.Request{AudioIndex: -1, SubtitleID: "pgs", MaxWidth: 854})
	if plan.Video == nil || !plan.Video.ToneMap || plan.Subtitle.Mode != decision.SubBurn {
		t.Fatalf("plan: %+v", plan)
	}
	m := manager(t, ffmpeg)
	s, err := m.Start(Params{Input: in, Plan: plan, Src: source, Duration: 12, Hardware: hw})
	if err != nil {
		t.Fatal(err)
	}
	checkChunk(t, s, 0)
	checkChunk(t, s, 1)
	if info := s.Info(); info.FellBack != "" || info.Backend != string(hw.Backend) {
		t.Fatalf("backend: %+v", info)
	}
	// The result is 8-bit SDR H.264 at the requested size.
	joined := filepath.Join(t.TempDir(), "joined.mp4")
	init, _ := os.ReadFile(filepath.Join(s.Dir, "init.mp4"))
	c0, _ := os.ReadFile(s.chunkPath(0))
	os.WriteFile(joined, append(init, c0...), 0o644)
	out, err := exec.Command(ffprobe, "-v", "error", "-select_streams", "v:0", "-show_entries",
		"stream=codec_name,pix_fmt,width,height,color_transfer", "-of", "default=noprint_wrappers=1", joined).Output()
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, want := range []string{"codec_name=h264", "pix_fmt=yuv420p", "width=854", "height=480"} {
		if !strings.Contains(got, want) {
			t.Fatalf("output stream lacks %s:\n%s", want, got)
		}
	}
	if strings.Contains(got, "smpte2084") {
		t.Fatalf("still tagged HDR:\n%s", got)
	}
	// The white subtitle bar (100,600 200x50 at 1280x720, so about
	// 67,400 133x33 at 854x480) is in the picture at 3 s.
	raw, err := exec.Command(ffmpeg, "-v", "error", "-ss", "3", "-i", joined, "-frames:v", "1",
		"-vf", "crop=40:16:110:408,format=gray", "-f", "rawvideo", "-").Output()
	if err != nil || len(raw) != 40*16 {
		t.Fatalf("frame grab: %v (%d bytes)", err, len(raw))
	}
	sum := 0
	for _, px := range raw {
		sum += int(px)
	}
	if avg := sum / len(raw); avg < 200 {
		t.Fatalf("subtitle not burned in: average luma %d where the white bar should be", avg)
	}
}

func TestHDRToneMapAndBurnSoftware(t *testing.T) {
	hdrTest(t, transcode.Hardware{Backend: transcode.Software})
}

func TestHDRToneMapAndBurnNVENC(t *testing.T) {
	ffmpeg, _ := tools(t)
	hw := transcode.Detect(context.Background(), ffmpeg, t.TempDir()).Hardware(transcode.NVENC)
	if hw.Backend != transcode.NVENC {
		t.Skip("no working NVENC here")
	}
	hdrTest(t, hw)
}

// Simultaneous requests must not get past the transcode limit together.
func TestTranscodeLimitUnderConcurrency(t *testing.T) {
	ffmpeg, ffprobe := tools(t)
	in := clip(t, ffmpeg)
	chrome, _ := decision.BuiltIn("chrome")
	source := src(in, t, ffprobe)
	plan := decision.Decide(source, chrome, decision.Request{AudioIndex: -1, ForceTranscode: true})
	m := manager(t, ffmpeg)
	m.MaxTranscodes = 2
	var wg sync.WaitGroup
	var mu sync.Mutex
	started, busy := 0, 0
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := m.Start(Params{UserID: fmt.Sprint("u", i), Input: in, Plan: plan, Src: source, Duration: 40})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				started++
			case err == ErrBusy:
				busy++
			default:
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if started != 2 || busy != 10 {
		t.Fatalf("started %d, refused %d; the limit is 2", started, busy)
	}
	if m.pendingStarts != 0 {
		t.Fatalf("%d starts still counted", m.pendingStarts)
	}
}

// One user cannot take every transcode slot, and a stream stopped for
// idleness gives its slot back.
func TestTranscodeSlotsPerUserAndIdle(t *testing.T) {
	ffmpeg, ffprobe := tools(t)
	in := clip(t, ffmpeg)
	chrome, _ := decision.BuiltIn("chrome")
	source := src(in, t, ffprobe)
	plan := decision.Decide(source, chrome, decision.Request{AudioIndex: -1, ForceTranscode: true})
	m := manager(t, ffmpeg)
	m.MaxTranscodes = 3
	start := func(user, dev string) (*Session, error) {
		return m.Start(Params{UserID: user, DeviceID: dev, Input: in, Plan: plan, Src: source, Duration: 40})
	}
	for _, d := range []string{"a", "b"} {
		if _, err := start("child", d); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := start("child", "c"); err != ErrBusy {
		t.Fatalf("a third stream for one user: %v, want busy", err)
	}
	other, err := start("admin", "x")
	if err != nil {
		t.Fatalf("another user is refused: %v", err)
	}
	// Idle: FFmpeg stops and the slot is free again, though the session stays.
	other.mu.Lock()
	done := other.run.done
	other.killRun()
	other.mu.Unlock()
	<-done
	if _, err := start("admin", "y"); err != nil {
		t.Fatalf("slot of an idle-stopped stream not given back: %v", err)
	}
}
