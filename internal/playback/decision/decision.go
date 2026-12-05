package decision

import (
	"slices"
	"strings"

	"muncher/internal/domain"
)

// Method is how a file reaches the client.
type Method string

const (
	// Direct: the file is served as it is (HTTP range requests).
	Direct Method = "direct"
	// Remux: video is copied into an HLS stream; audio is copied or converted.
	Remux Method = "remux"
	// Transcode: video is encoded again.
	Transcode Method = "transcode"
)

// Reasons are stable codes, shown to people and kept in play history.
const (
	ReasonForced        = "forced"
	ReasonContainer     = "container"
	ReasonVideoCodec    = "video_codec"
	ReasonVideoProfile  = "video_profile"
	ReasonVideoLevel    = "video_level"
	ReasonVideoBitDepth = "video_bit_depth"
	ReasonVideoHDR      = "video_hdr"
	ReasonResolution    = "video_resolution"
	ReasonBitrate       = "bitrate"
	ReasonAudioCodec    = "audio_codec"
	ReasonAudioChannels = "audio_channels"
	ReasonAudioTrack    = "audio_track"
	ReasonSubtitleBurn  = "subtitle_burn"
)

// Source is what a file contains (from the probe).
type Source struct {
	Container string
	Bitrate   int64 // whole file, bits per second; 0 unknown
	Video     *Video
	Audio     []Audio
	Subtitles []Subtitle
}

// Video is the main video stream.
type Video struct {
	Index     int
	Codec     string
	Profile   string
	Level     int
	Width     int
	Height    int
	BitDepth  int
	HDR       string // "", "HDR10", "HLG", "Dolby Vision", "Dolby Vision, HDR10"
	Bitrate   int64
	FrameRate float64
}

// Audio is one audio stream.
type Audio struct {
	Index    int
	Codec    string
	Channels int
	Language string
	Default  bool
	Bitrate  int64
}

// Subtitle is one subtitle stream, embedded or in a file next to the video.
type Subtitle struct {
	ID       string
	Index    int // stream index in the video file; -1 for external files
	Codec    string
	External bool
	Language string
	Forced   bool
	Default  bool
}

// IsImage reports whether a subtitle format is a picture (PGS, VobSub, DVB).
func (s Subtitle) IsImage() bool {
	switch s.Codec {
	case "hdmv_pgs_subtitle", "pgssub", "dvd_subtitle", "dvdsub", "dvb_subtitle", "dvbsub", "xsub":
		return true
	}
	return false
}

// Request is what the viewer asked for.
type Request struct {
	AudioIndex     int    // stream index; -1 picks the default
	SubtitleID     string // "" for none
	MaxBitrate     int64  // bits per second; 0 unlimited
	MaxWidth       int    // 0: 1920 when transcoding
	ForceTranscode bool
	// Ceiling is a level (see Levels) the admin allows this person at most,
	// for this connection; "" is none. Whatever else the request says, the
	// plan stays inside it.
	Ceiling string
}

// VideoOut describes an encode.
type VideoOut struct {
	Codec   string // h264
	Width   int
	Height  int
	Bitrate int64
	ToneMap bool // HDR to SDR
}

// AudioOut describes the audio of a stream.
type AudioOut struct {
	Index    int // -1: no audio
	Copy     bool
	Codec    string
	Channels int
	Bitrate  int64
}

// Subtitle delivery modes.
const (
	SubNone     = ""
	SubVTT      = "vtt"      // separate WebVTT track
	SubEmbedded = "embedded" // left in the file for the client to render
	SubBurn     = "burn"     // drawn into the video
)

// SubOut is how the chosen subtitle reaches the client.
type SubOut struct {
	ID   string
	Mode string
	// Index is the stream to burn; -1 for an external file.
	Index int
}

// Plan is the decision.
type Plan struct {
	Method   Method
	Reasons  []string
	Video    *VideoOut // nil: copied or direct
	Audio    AudioOut
	Subtitle SubOut
}

func (p *Plan) because(r ...string) {
	for _, x := range r {
		if !slices.Contains(p.Reasons, x) {
			p.Reasons = append(p.Reasons, x)
		}
	}
}

// DefaultMaxWidth caps transcodes unless the viewer asks for more.
const DefaultMaxWidth = 1920

// Decide picks direct play, remux or transcode.
func Decide(src Source, prof *Profile, req Request) Plan {
	plan := decide(src, prof, req, false)
	// A client that draws picture subtitles itself only gets them in the
	// file; any stream has to burn them in.
	if plan.Subtitle.Mode == SubEmbedded && plan.Method != Direct {
		plan = decide(src, prof, req, true)
	}
	return plan
}

func decide(src Source, prof *Profile, req Request, burnImages bool) Plan {
	if src.Video == nil {
		// Audio only: the ceiling is about picture quality.
		req.Ceiling = ""
	}
	req = req.capped()
	plan := Plan{Audio: AudioOut{Index: -1}}

	audio := pickAudio(src.Audio, req.AudioIndex)
	sub := pickSubtitle(src.Subtitles, req.SubtitleID)

	// Video checks for playing the source stream as it is.
	var videoProblems []string
	if src.Video != nil {
		videoProblems = videoIssues(*src.Video, prof)
	}
	overBitrate := req.MaxBitrate > 0 && (src.Bitrate > req.MaxBitrate || (src.Bitrate <= 0 && req.limited()))
	overCeiling := req.overCeiling(src.Video)

	// Audio checks.
	var audioProblems []string
	audioHLSCopy := false
	if audio != nil {
		audioProblems = audioIssues(*audio, prof)
		audioHLSCopy = len(audioProblems) == 0 && prof.hlsAudio(audio.Codec)
	}
	trackOK := audio == nil || prof.AudioTrackSwitch || audio.Index == firstAudioIndex(src.Audio)

	// Subtitles.
	burn := false
	if sub != nil {
		plan.Subtitle = SubOut{ID: sub.ID, Index: sub.Index}
		switch {
		case !sub.IsImage() && prof.TextSubtitles:
			plan.Subtitle.Mode = SubVTT
		case sub.IsImage() && prof.ImageSubtitles && !sub.External && !burnImages:
			plan.Subtitle.Mode = SubEmbedded
		default:
			plan.Subtitle.Mode = SubBurn
			burn = true
		}
	}

	containerOK := slices.Contains(prof.Containers, src.Container)
	videoOK := len(videoProblems) == 0 && !overBitrate && !overCeiling
	// Audio-only files have nothing to copy or encode on the video side.
	videoCopyHLS := videoOK && (src.Video == nil || prof.hlsVideo(src.Video.Codec))

	switch {
	case req.ForceTranscode, burn, !videoCopyHLS && (!videoOK || !containerOK || len(audioProblems) > 0 || !trackOK):
		plan.Method = Transcode
		if req.ForceTranscode {
			plan.because(ReasonForced)
		}
		if burn {
			plan.because(ReasonSubtitleBurn)
		}
		plan.because(videoProblems...)
		if overBitrate {
			plan.because(ReasonBitrate)
		}
		if overCeiling {
			plan.because(ReasonResolution)
		}
		if len(plan.Reasons) == 0 {
			// The video would play, but not in an HLS stream from this
			// container, and something else forces a stream.
			plan.because(ReasonVideoCodec)
		}
		if !containerOK {
			plan.because(ReasonContainer)
		}
		if src.Video != nil {
			plan.Video = encodeTarget(*src.Video, prof, req)
		}
	case containerOK && len(audioProblems) == 0 && trackOK:
		plan.Method = Direct
	default:
		plan.Method = Remux
		if !containerOK {
			plan.because(ReasonContainer)
		}
		if !trackOK {
			plan.because(ReasonAudioTrack)
		}
	}

	if audio != nil {
		plan.Audio.Index = audio.Index
		switch {
		case plan.Method == Direct:
			plan.Audio.Copy, plan.Audio.Codec, plan.Audio.Channels = true, audio.Codec, audio.Channels
		case audioHLSCopy:
			plan.Audio.Copy, plan.Audio.Codec, plan.Audio.Channels = true, audio.Codec, audio.Channels
		default:
			plan.because(audioProblems...)
			if len(audioProblems) == 0 {
				plan.because(ReasonAudioCodec) // fine in a file, not in HLS
			}
			plan.Audio.Codec = "aac"
			plan.Audio.Channels = aacChannels(audio.Channels, prof)
			plan.Audio.Bitrate = aacBitrate(plan.Audio.Channels)
		}
	}
	return plan
}

func pickAudio(list []Audio, index int) *Audio {
	if len(list) == 0 {
		return nil
	}
	for i := range list {
		if index >= 0 && list[i].Index == index {
			return &list[i]
		}
	}
	for i := range list {
		if list[i].Default {
			return &list[i]
		}
	}
	return &list[0]
}

func firstAudioIndex(list []Audio) int {
	first := -1
	for _, a := range list {
		if first == -1 || a.Index < first {
			first = a.Index
		}
	}
	return first
}

func pickSubtitle(list []Subtitle, id string) *Subtitle {
	if id == "" {
		return nil
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

func videoIssues(v Video, prof *Profile) []string {
	caps, ok := prof.videoCaps(v.Codec)
	if !ok {
		return []string{ReasonVideoCodec}
	}
	var out []string
	if len(caps.Profiles) > 0 && v.Profile != "" && !containsFold(caps.Profiles, v.Profile) {
		out = append(out, ReasonVideoProfile)
	}
	if caps.MaxLevel > 0 && v.Level > caps.MaxLevel {
		out = append(out, ReasonVideoLevel)
	}
	maxDepth := caps.MaxBitDepth
	if maxDepth == 0 {
		maxDepth = 8
	}
	if v.BitDepth > maxDepth {
		out = append(out, ReasonVideoBitDepth)
	}
	if v.HDR != "" && !hdrSupported(v.HDR, caps.HDR) {
		out = append(out, ReasonVideoHDR)
	}
	if (caps.MaxWidth > 0 && v.Width > caps.MaxWidth) || (caps.MaxHeight > 0 && v.Height > caps.MaxHeight) {
		out = append(out, ReasonResolution)
	}
	return out
}

// hdrSupported: "Dolby Vision, HDR10" plays wherever HDR10 does (profile 8
// has an HDR10 base layer); plain "Dolby Vision" needs Dolby Vision.
func hdrSupported(src string, caps []string) bool {
	for _, part := range strings.Split(src, ", ") {
		if slices.Contains(caps, part) {
			return true
		}
	}
	return false
}

func audioIssues(a Audio, prof *Profile) []string {
	caps, ok := prof.Audio[a.Codec]
	if !ok {
		return []string{ReasonAudioCodec}
	}
	maxCh := caps.MaxChannels
	if maxCh == 0 {
		maxCh = 2
	}
	if a.Channels > maxCh {
		return []string{ReasonAudioChannels}
	}
	return nil
}

func aacChannels(src int, prof *Profile) int {
	maxCh := 2
	if c, ok := prof.Audio["aac"]; ok && c.MaxChannels > 0 {
		maxCh = c.MaxChannels
	}
	maxCh = min(maxCh, 6)
	if src <= 0 {
		return 2
	}
	if src > maxCh {
		// 7.1 to a 6-channel limit becomes 5.1; anything else to stereo.
		if maxCh >= 6 && src >= 6 {
			return 6
		}
		return 2
	}
	return src
}

func aacBitrate(ch int) int64 {
	switch {
	case ch <= 1:
		return 96_000
	case ch == 2:
		return 160_000
	default:
		return int64(ch) * 64_000
	}
}

// encodeTarget sizes an H.264 encode: never larger than the source, within
// the width cap, and with a bitrate that fits the viewer's limit.
func encodeTarget(v Video, prof *Profile, req Request) *VideoOut {
	maxW := req.MaxWidth
	if maxW <= 0 {
		maxW = DefaultMaxWidth
	}
	if c, ok := prof.Video["h264"]; ok && c.MaxWidth > 0 {
		maxW = min(maxW, c.MaxWidth)
	}
	// A low limit also lowers the resolution, or the picture turns to mush.
	if req.MaxBitrate > 0 {
		switch {
		case req.MaxBitrate < 1_500_000:
			maxW = min(maxW, 854)
		case req.MaxBitrate < 4_000_000:
			maxW = min(maxW, 1280)
		}
	}
	w, h := v.Width, v.Height
	if w <= 0 || h <= 0 {
		w, h = 1280, 720
	}
	if w > maxW {
		h = h * maxW / w
		w = maxW
	}
	w, h = even(w), even(h)

	var rate int64
	switch {
	case h <= 480:
		rate = 1_500_000
	case h <= 720:
		rate = 4_000_000
	case h <= 1088:
		rate = 8_000_000
	default:
		rate = 20_000_000
	}
	if req.MaxBitrate > 0 {
		rate = min(rate, req.MaxBitrate*9/10-192_000)
	}
	if v.Bitrate > 0 && w == even(v.Width) && v.Codec == "h264" {
		rate = min(rate, v.Bitrate)
	}
	rate = max(rate, 300_000)
	return &VideoOut{Codec: "h264", Width: w, Height: h, Bitrate: rate, ToneMap: v.HDR != ""}
}

func even(n int) int { return n &^ 1 }

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// FromStreams builds a Source from a probed file.
func FromStreams(f *domain.MediaFile, streams []*domain.Stream) Source {
	src := Source{Container: f.Container}
	if f.Bitrate != nil {
		src.Bitrate = *f.Bitrate
	}
	intOr := func(p *int) int {
		if p == nil {
			return 0
		}
		return *p
	}
	var mainVideo *domain.Stream
	for _, s := range streams {
		if s.Kind == "video" && !isCoverArt(s) && (mainVideo == nil || (s.Default && !mainVideo.Default)) {
			mainVideo = s
		}
	}
	if v := mainVideo; v != nil {
		src.Video = &Video{
			Index: v.Index, Codec: v.Codec, Profile: v.Profile, Level: intOr(v.Level), Width: intOr(v.Width),
			Height: intOr(v.Height), BitDepth: intOr(v.BitDepth), HDR: v.HDRFormat,
		}
		if src.Video.BitDepth == 0 {
			src.Video.BitDepth = 8
		}
		if v.Bitrate != nil {
			src.Video.Bitrate = *v.Bitrate
		}
		if v.FrameRate != nil {
			src.Video.FrameRate = *v.FrameRate
		}
	}
	for _, s := range streams {
		switch s.Kind {
		case "audio":
			a := Audio{Index: s.Index, Codec: s.Codec, Channels: intOr(s.Channels), Language: s.Language, Default: s.Default}
			if s.Bitrate != nil {
				a.Bitrate = *s.Bitrate
			}
			src.Audio = append(src.Audio, a)
		case "subtitle":
			idx := s.Index
			if s.External {
				idx = -1
			}
			src.Subtitles = append(src.Subtitles, Subtitle{
				ID: s.ID, Index: idx, Codec: s.Codec, External: s.External, Language: s.Language,
				Forced: s.Forced, Default: s.Default,
			})
		}
	}
	return src
}

// isCoverArt: MKV and MP4 attach posters as single-frame video streams.
func isCoverArt(s *domain.Stream) bool {
	return s.Codec == "mjpeg" || s.Codec == "png" || s.Codec == "bmp"
}
