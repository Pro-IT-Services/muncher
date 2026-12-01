package probe

import (
	"context"
	"path/filepath"
	"testing"

	"muncher/internal/testmedia"
)

// A trimmed real ffprobe output: 4K Dolby Vision profile 8 with an HDR10 base
// layer, two audio tracks, forced subtitles, cover art and chapters.
const dvSample = `{
 "streams": [
  {"index":0,"codec_name":"hevc","profile":"Main 10","codec_type":"video","width":3840,"height":2160,
   "pix_fmt":"yuv420p10le","level":153,"color_transfer":"smpte2084","color_primaries":"bt2020",
   "r_frame_rate":"24000/1001","avg_frame_rate":"24000/1001","disposition":{"default":1,"forced":0},
   "tags":{"language":"und","BPS":"52341234"},
   "side_data_list":[{"side_data_type":"DOVI configuration record","dv_profile":8,"dv_level":6}]},
  {"index":1,"codec_name":"truehd","codec_type":"audio","sample_rate":"48000","channels":8,
   "channel_layout":"7.1","disposition":{"default":1},"tags":{"language":"eng","title":"Atmos"}},
  {"index":2,"codec_name":"ac3","codec_type":"audio","sample_rate":"48000","channels":6,
   "channel_layout":"5.1(side)","bit_rate":"640000","disposition":{"default":0},"tags":{"language":"slk"}},
  {"index":3,"codec_name":"hdmv_pgs_subtitle","codec_type":"subtitle","disposition":{"default":0,"forced":1},
   "tags":{"language":"eng","title":"Forced"}},
  {"index":4,"codec_name":"mjpeg","codec_type":"video","width":600,"height":900,"disposition":{"attached_pic":1}}
 ],
 "chapters": [
  {"id":1,"start_time":"0.000000","end_time":"300.500000","tags":{"title":"Chapter 1"}},
  {"id":2,"start_time":"300.500000","end_time":"7000.000000","tags":{}}
 ],
 "format": {"format_name":"matroska,webm","duration":"7000.123000","bit_rate":"60000000"}
}`

func TestParseDolbyVisionSample(t *testing.T) {
	r, err := Parse([]byte(dvSample), ".mkv")
	if err != nil {
		t.Fatal(err)
	}
	if r.Container != "mkv" || *r.DurationMs != 7_000_123 || *r.Bitrate != 60_000_000 || len(r.Streams) != 5 {
		t.Fatalf("result: %+v", r)
	}
	v := r.Streams[0]
	if v.Kind != "video" || *v.Width != 3840 || *v.FrameRate != 23.976 || *v.BitDepth != 10 ||
		v.HDRFormat != "Dolby Vision, HDR10" || *v.DVProfile != 8 || v.Language != "" || *v.Bitrate != 52341234 {
		t.Fatalf("video: %+v", v)
	}
	if Label(MainVideo(r.Streams)) != "4K Dolby Vision, HDR10 HEVC" {
		t.Fatalf("label %q", Label(MainVideo(r.Streams)))
	}
	if a := MainAudio(r.Streams); a.Codec != "truehd" || *a.Channels != 8 || a.Title != "Atmos" || a.Language != "eng" {
		t.Fatalf("audio: %+v", a)
	}
	if s := r.Streams[3]; s.Kind != "subtitle" || !s.Forced {
		t.Fatalf("subtitle: %+v", s)
	}
	if r.Streams[4].Kind != "attachment" {
		t.Fatal("cover art should be an attachment, not a video stream")
	}
	if len(r.Chapters) != 2 || r.Chapters[0].Title != "Chapter 1" || r.Chapters[1].StartMs != 300_500 {
		t.Fatalf("chapters: %+v", r.Chapters)
	}
}

func TestContainerAndResolution(t *testing.T) {
	cases := map[[2]string]string{
		{"matroska,webm", ".webm"}:          "webm",
		{"mov,mp4,m4a,3gp,3g2,mj2", ".m4v"}: "mp4",
		{"mov,mp4,m4a,3gp,3g2,mj2", ".mov"}: "mov",
		{"mpegts", ".ts"}:                   "ts",
		{"avi", ".avi"}:                     "avi",
	}
	for in, want := range cases {
		if got := Container(in[0], in[1]); got != want {
			t.Errorf("Container(%v) = %q, want %q", in, got, want)
		}
	}
	w, h := 1920, 800 // scope 1080p
	if Resolution(&w, &h) != "1080p" {
		t.Error("scope 1080p")
	}
	w, h = 720, 576
	if Resolution(&w, &h) != "480p" {
		t.Errorf("PAL DVD: %s", Resolution(&w, &h))
	}
}

func TestProbeRealFiles(t *testing.T) {
	testmedia.Require(t)
	path, err := Find("")
	if err != nil {
		t.Fatal(err)
	}
	p := New(path)
	dir := t.TempDir()

	mp4 := filepath.Join(dir, "a.mp4")
	testmedia.Make(t, mp4, testmedia.Options{Seconds: 2, Audio: true, Chapters: true, Language: "slk"})
	r, err := p.Probe(context.Background(), mp4)
	if err != nil {
		t.Fatal(err)
	}
	if r.Container != "mp4" || r.DurationMs == nil || *r.DurationMs < 1900 || *r.DurationMs > 2200 {
		t.Fatalf("mp4: %+v", r)
	}
	v, a := MainVideo(r.Streams), MainAudio(r.Streams)
	if v == nil || v.Codec != "h264" || *v.Width != 320 || a == nil || a.Codec != "aac" || a.Language != "slk" {
		t.Fatalf("mp4 streams: %+v %+v", v, a)
	}
	if len(r.Chapters) != 2 || r.Chapters[0].Title != "Opening" {
		t.Fatalf("chapters: %+v", r.Chapters)
	}

	hdr := filepath.Join(dir, "hdr.mkv")
	testmedia.Make(t, hdr, testmedia.Options{VideoCodec: "libx265", HDR10: true})
	r, err = p.Probe(context.Background(), hdr)
	if err != nil {
		t.Fatal(err)
	}
	v = MainVideo(r.Streams)
	if r.Container != "mkv" || v.Codec != "hevc" || v.HDRFormat != "HDR10" || *v.BitDepth != 10 {
		t.Fatalf("hdr: %+v", v)
	}

	if _, err := p.Probe(context.Background(), filepath.Join(dir, "missing.mkv")); err == nil {
		t.Fatal("probing a missing file succeeded")
	}
}
