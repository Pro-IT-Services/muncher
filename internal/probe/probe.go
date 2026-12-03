// Package probe reads media file details with ffprobe, run as a subprocess.
package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"muncher/internal/domain"
)

// ErrNotFound is returned when no ffprobe binary is available.
var ErrNotFound = errors.New("ffprobe not found; install FFmpeg or set MUNCHER_FFPROBE")

// Find locates ffprobe: an explicit path, then MUNCHER_FFPROBE, then the
// copy shipped with Muncher (see Bundled), then PATH.
func Find(explicit string) (string, error) {
	for _, p := range []string{explicit, os.Getenv("MUNCHER_FFPROBE")} {
		if p != "" {
			if _, err := os.Stat(p); err != nil {
				return "", fmt.Errorf("ffprobe at %s: %w", p, err)
			}
			return p, nil
		}
	}
	if p := Bundled("ffprobe"); p != "" {
		return p, nil
	}
	p, err := exec.LookPath("ffprobe")
	if err != nil {
		return "", ErrNotFound
	}
	return p, nil
}

// Prober runs ffprobe.
type Prober struct {
	Path    string
	Timeout time.Duration
}

// New returns a prober for the ffprobe binary at path.
func New(path string) *Prober { return &Prober{Path: path, Timeout: 2 * time.Minute} }

// Version returns ffprobe's version line.
func (p *Prober) Version(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, p.Path, "-hide_banner", "-version").Output()
	if err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(string(out), "\n")
	return strings.TrimSpace(line), nil
}

// Result is what a probe found.
type Result struct {
	Raw        string // compact ffprobe JSON, kept for later decisions
	Container  string
	DurationMs *int64
	Bitrate    *int64
	Streams    []*domain.Stream
	Chapters   []*domain.Chapter
	// Tags are the file's own tags (artist, album, title …). Ogg and Opus
	// keep them on the audio stream; those are merged in.
	Tags map[string]string
}

// Probe inspects a file. The path is passed as a separate argument after
// "--"-free positional use, never through a shell.
func (p *Prober) Probe(ctx context.Context, file string) (*Result, error) {
	ctx, cancel := context.WithTimeout(ctx, p.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.Path,
		"-v", "error", "-hide_banner",
		"-print_format", "json",
		"-show_format", "-show_streams", "-show_chapters",
		"-i", Input(file))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 500 {
			msg = msg[:500]
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("ffprobe timed out after %s", p.Timeout)
		}
		return nil, fmt.Errorf("ffprobe: %v: %s", err, msg)
	}
	r, err := Parse(stdout.Bytes(), filepath.Ext(file))
	if err == nil && IsDisc(file) {
		r.Container = DiscContainer
	}
	return r, err
}

// ── ffprobe JSON ─────────────────────────────────────────────────────────

type ffOutput struct {
	Format   ffFormat    `json:"format"`
	Streams  []ffStream  `json:"streams"`
	Chapters []ffChapter `json:"chapters"`
}

type ffFormat struct {
	FormatName string            `json:"format_name"`
	Duration   string            `json:"duration"`
	BitRate    string            `json:"bit_rate"`
	Tags       map[string]string `json:"tags"`
}

type ffStream struct {
	Index            int               `json:"index"`
	CodecType        string            `json:"codec_type"`
	CodecName        string            `json:"codec_name"`
	Profile          string            `json:"profile"`
	Level            *int              `json:"level"`
	Width            *int              `json:"width"`
	Height           *int              `json:"height"`
	PixFmt           string            `json:"pix_fmt"`
	ColorTransfer    string            `json:"color_transfer"`
	ColorPrimaries   string            `json:"color_primaries"`
	BitsPerRawSample string            `json:"bits_per_raw_sample"`
	AvgFrameRate     string            `json:"avg_frame_rate"`
	RFrameRate       string            `json:"r_frame_rate"`
	Channels         *int              `json:"channels"`
	ChannelLayout    string            `json:"channel_layout"`
	SampleRate       string            `json:"sample_rate"`
	BitRate          string            `json:"bit_rate"`
	Disposition      map[string]int    `json:"disposition"`
	Tags             map[string]string `json:"tags"`
	SideData         []ffSideData      `json:"side_data_list"`
}

type ffSideData struct {
	Type      string `json:"side_data_type"`
	DVProfile *int   `json:"dv_profile"`
}

type ffChapter struct {
	ID        int64             `json:"id"`
	StartTime string            `json:"start_time"`
	EndTime   string            `json:"end_time"`
	Tags      map[string]string `json:"tags"`
}

func secondsToMs(s string) *int64 {
	f, err := strconv.ParseFloat(s, 64)
	// A container can claim any length: one that is not a number or longer
	// than a month is treated as unknown.
	if err != nil || f < 0 || math.IsNaN(f) || math.IsInf(f, 0) || f > 31*24*3600 {
		return nil
	}
	ms := int64(f * 1000)
	return &ms
}

func parseInt64(s string) *int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return nil
	}
	return &n
}

func parseIntP(s string) *int {
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return nil
	}
	return &n
}

func frameRate(r string) *float64 {
	num, den, ok := strings.Cut(r, "/")
	if !ok {
		return nil
	}
	n, err1 := strconv.ParseFloat(num, 64)
	d, err2 := strconv.ParseFloat(den, 64)
	if err1 != nil || err2 != nil || d == 0 || n == 0 {
		return nil
	}
	v := float64(int64(n/d*1000+0.5)) / 1000 // three decimals: 23.976
	return &v
}

func tag(tags map[string]string, keys ...string) string {
	for _, k := range keys {
		for tk, v := range tags {
			if strings.EqualFold(tk, k) {
				return v
			}
		}
	}
	return ""
}

// Container maps ffprobe's format name and the file extension to a short name.
func Container(formatName, ext string) string {
	ext = strings.ToLower(strings.TrimPrefix(ext, "."))
	switch {
	case strings.Contains(formatName, "matroska"):
		if ext == "webm" {
			return "webm"
		}
		return "mkv"
	case strings.HasPrefix(formatName, "mov,mp4"):
		if ext == "mov" {
			return "mov"
		}
		return "mp4"
	case formatName == "mpegts":
		return "ts"
	}
	name, _, _ := strings.Cut(formatName, ",")
	return name
}

// Parse converts ffprobe JSON output.
func Parse(raw []byte, ext string) (*Result, error) {
	var out ffOutput
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("ffprobe output: %w", err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return nil, err
	}
	r := &Result{
		Raw:        compact.String(),
		Container:  Container(out.Format.FormatName, ext),
		DurationMs: secondsToMs(out.Format.Duration),
		Bitrate:    parseInt64(out.Format.BitRate),
		Tags:       map[string]string{},
	}
	for k, v := range out.Format.Tags {
		r.Tags[k] = v
	}
	for _, s := range out.Streams {
		if s.CodecType == "audio" && s.Disposition["attached_pic"] != 1 {
			for k, v := range s.Tags {
				if tag(r.Tags, k) == "" {
					r.Tags[k] = v
				}
			}
			break
		}
	}
	for _, s := range out.Streams {
		kind := s.CodecType
		switch kind {
		case "video", "audio", "subtitle", "attachment":
		default:
			kind = "data"
		}
		// Cover art is stored as a video stream with attached_pic.
		if kind == "video" && s.Disposition["attached_pic"] == 1 {
			kind = "attachment"
		}
		st := &domain.Stream{
			Index: s.Index, Kind: kind, Codec: s.CodecName, Profile: s.Profile, Level: s.Level,
			Language: normLang(tag(s.Tags, "language")), Title: tag(s.Tags, "title"),
			Default: s.Disposition["default"] == 1, Forced: s.Disposition["forced"] == 1,
			Width: s.Width, Height: s.Height, PixFmt: s.PixFmt, ColorTransfer: s.ColorTransfer,
			ColorPrimaries: s.ColorPrimaries, Channels: s.Channels, ChannelLayout: s.ChannelLayout,
			SampleRate: parseIntP(s.SampleRate), Bitrate: parseInt64(s.BitRate),
		}
		if st.Bitrate == nil {
			st.Bitrate = parseInt64(tag(s.Tags, "BPS", "BPS-eng"))
		}
		if kind == "video" {
			st.FrameRate = frameRate(s.AvgFrameRate)
			if st.FrameRate == nil {
				st.FrameRate = frameRate(s.RFrameRate)
			}
			st.BitDepth = parseIntP(s.BitsPerRawSample)
			if st.BitDepth == nil {
				st.BitDepth = bitDepthFromPixFmt(s.PixFmt)
			}
			for _, sd := range s.SideData {
				if strings.Contains(strings.ToLower(sd.Type), "dovi") && sd.DVProfile != nil {
					st.DVProfile = sd.DVProfile
				}
			}
			st.HDRFormat = hdrFormat(s.ColorTransfer, st.DVProfile)
		}
		if kind != "video" && kind != "audio" && kind != "subtitle" {
			st.Width, st.Height = nil, nil
		}
		r.Streams = append(r.Streams, st)
	}
	for i, c := range out.Chapters {
		start, end := secondsToMs(c.StartTime), secondsToMs(c.EndTime)
		if start == nil || end == nil {
			continue
		}
		r.Chapters = append(r.Chapters, &domain.Chapter{Index: i, StartMs: *start, EndMs: *end, Title: tag(c.Tags, "title")})
	}
	return r, nil
}

func bitDepthFromPixFmt(p string) *int {
	switch {
	case p == "":
		return nil
	case strings.Contains(p, "12le") || strings.Contains(p, "12be"):
		n := 12
		return &n
	case strings.Contains(p, "10le") || strings.Contains(p, "10be") || p == "p010le":
		n := 10
		return &n
	}
	n := 8
	return &n
}

func hdrFormat(transfer string, dvProfile *int) string {
	var hdr string
	switch transfer {
	case "smpte2084":
		hdr = "HDR10"
	case "arib-std-b67":
		hdr = "HLG"
	}
	if dvProfile != nil {
		if hdr != "" {
			return "Dolby Vision, " + hdr
		}
		return "Dolby Vision"
	}
	return hdr
}

func normLang(l string) string {
	l = strings.ToLower(strings.TrimSpace(l))
	if l == "und" {
		return ""
	}
	return l
}

// ── labels ───────────────────────────────────────────────────────────────

// MainVideo returns the first real video stream, preferring the default one.
func MainVideo(streams []*domain.Stream) *domain.Stream {
	var first *domain.Stream
	for _, s := range streams {
		if s.Kind != "video" {
			continue
		}
		if s.Default {
			return s
		}
		if first == nil {
			first = s
		}
	}
	return first
}

// MainAudio returns the default audio stream, or the first one.
func MainAudio(streams []*domain.Stream) *domain.Stream {
	var first *domain.Stream
	for _, s := range streams {
		if s.Kind != "audio" {
			continue
		}
		if s.Default {
			return s
		}
		if first == nil {
			first = s
		}
	}
	return first
}

// Resolution names a picture size: 2160p, 1080p, 720p, 480p or SD.
func Resolution(width, height *int) string {
	if width == nil || height == nil {
		return ""
	}
	w, h := *width, *height
	switch {
	case w >= 3200 || h >= 1800:
		return "4K"
	case w >= 1700 || h >= 1000:
		return "1080p"
	case w >= 1200 || h >= 700:
		return "720p"
	case h >= 470:
		return "480p"
	}
	return "SD"
}

var codecNames = map[string]string{
	"h264": "H.264", "hevc": "HEVC", "av1": "AV1", "vp9": "VP9", "vp8": "VP8", "mpeg2video": "MPEG-2",
	"mpeg4": "MPEG-4", "vc1": "VC-1", "msmpeg4v3": "DivX",
}

// CodecName is a display name for a video codec.
func CodecName(codec string) string {
	if n, ok := codecNames[codec]; ok {
		return n
	}
	return strings.ToUpper(codec)
}

// Label describes a version for people: "4K HDR10 HEVC", "1080p H.264".
func Label(video *domain.Stream) string {
	if video == nil {
		return ""
	}
	parts := []string{}
	if r := Resolution(video.Width, video.Height); r != "" {
		parts = append(parts, r)
	}
	if video.HDRFormat != "" {
		parts = append(parts, video.HDRFormat)
	}
	parts = append(parts, CodecName(video.Codec))
	return strings.Join(parts, " ")
}
