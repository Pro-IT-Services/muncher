package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/forwarded"
	"muncher/internal/library"
	"muncher/internal/playback"
	"muncher/internal/playback/decision"
	"muncher/internal/playback/hls"
	"muncher/internal/probe"
	"muncher/internal/subtitle"
)

// jfPlay is one playback an app announced with PlaybackInfo or Playing.
type jfPlay struct {
	id        string // PlaySessionId
	userID    string
	itemID    string
	versionID string
	profile   *decision.Profile // nil: the app plays any file as it is
	audio     int               // Jellyfin stream index; -1: default
	sub       int               // -1: none
	maxRate   int64
	startMs   int64
	sessionID string // HLS session, once started
	playID    string // history entry
	used      time.Time
}

func (s *jfServer) newPlay(p *jfPlay) {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	p.id, p.used = hex.EncodeToString(b), time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, old := range s.plays {
		if time.Since(old.used) > 12*time.Hour {
			delete(s.plays, k)
		}
	}
	s.plays[p.id] = p
}

func (s *jfServer) play(userID, id string) *jfPlay {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.plays[id]
	if p == nil || p.userID != userID {
		return nil
	}
	p.used = time.Now()
	return p
}

// ── media sources ────────────────────────────────────────────────────────

type jfMediaStream struct {
	Codec                  string   `json:"Codec"`
	Language               string   `json:"Language,omitempty"`
	Title                  string   `json:"Title,omitempty"`
	DisplayTitle           string   `json:"DisplayTitle"`
	Profile                string   `json:"Profile,omitempty"`
	Level                  *float64 `json:"Level,omitempty"`
	IsDefault              bool     `json:"IsDefault"`
	IsForced               bool     `json:"IsForced"`
	IsExternal             bool     `json:"IsExternal"`
	IsInterlaced           bool     `json:"IsInterlaced"`
	IsTextSubtitleStream   bool     `json:"IsTextSubtitleStream"`
	SupportsExternalStream bool     `json:"SupportsExternalStream"`
	Type                   string   `json:"Type"`
	Index                  int      `json:"Index"`
	Width                  int      `json:"Width,omitempty"`
	Height                 int      `json:"Height,omitempty"`
	AverageFrameRate       *float64 `json:"AverageFrameRate,omitempty"`
	RealFrameRate          *float64 `json:"RealFrameRate,omitempty"`
	BitRate                *int64   `json:"BitRate,omitempty"`
	BitDepth               *int     `json:"BitDepth,omitempty"`
	PixelFormat            string   `json:"PixelFormat,omitempty"`
	ColorTransfer          string   `json:"ColorTransfer,omitempty"`
	ColorPrimaries         string   `json:"ColorPrimaries,omitempty"`
	VideoRange             string   `json:"VideoRange,omitempty"`
	VideoRangeType         string   `json:"VideoRangeType,omitempty"`
	Channels               *int     `json:"Channels,omitempty"`
	ChannelLayout          string   `json:"ChannelLayout,omitempty"`
	SampleRate             *int     `json:"SampleRate,omitempty"`
	DeliveryMethod         string   `json:"DeliveryMethod,omitempty"`
	DeliveryURL            string   `json:"DeliveryUrl,omitempty"`
	IsAVC                  bool     `json:"IsAVC,omitempty"`

	stream *domain.Stream
}

type jfMediaSource struct {
	Protocol                   string            `json:"Protocol"`
	ID                         string            `json:"Id"`
	Type                       string            `json:"Type"`
	Container                  string            `json:"Container"`
	Size                       int64             `json:"Size,omitempty"`
	Name                       string            `json:"Name"`
	IsRemote                   bool              `json:"IsRemote"`
	ETag                       string            `json:"ETag,omitempty"`
	RunTimeTicks               *int64            `json:"RunTimeTicks,omitempty"`
	ReadAtNativeFramerate      bool              `json:"ReadAtNativeFramerate"`
	IgnoreDts                  bool              `json:"IgnoreDts"`
	IgnoreIndex                bool              `json:"IgnoreIndex"`
	GenPtsInput                bool              `json:"GenPtsInput"`
	SupportsTranscoding        bool              `json:"SupportsTranscoding"`
	SupportsDirectStream       bool              `json:"SupportsDirectStream"`
	SupportsDirectPlay         bool              `json:"SupportsDirectPlay"`
	IsInfiniteStream           bool              `json:"IsInfiniteStream"`
	RequiresOpening            bool              `json:"RequiresOpening"`
	RequiresClosing            bool              `json:"RequiresClosing"`
	RequiresLooping            bool              `json:"RequiresLooping"`
	SupportsProbing            bool              `json:"SupportsProbing"`
	VideoType                  string            `json:"VideoType"`
	MediaStreams               []*jfMediaStream  `json:"MediaStreams"`
	MediaAttachments           []any             `json:"MediaAttachments"`
	Formats                    []string          `json:"Formats"`
	Bitrate                    *int64            `json:"Bitrate,omitempty"`
	RequiredHTTPHeaders        map[string]string `json:"RequiredHttpHeaders"`
	DefaultAudioStreamIndex    *int              `json:"DefaultAudioStreamIndex,omitempty"`
	DefaultSubtitleStreamIndex *int              `json:"DefaultSubtitleStreamIndex,omitempty"`
	TranscodingURL             string            `json:"TranscodingUrl,omitempty"`
	TranscodingSubProtocol     string            `json:"TranscodingSubProtocol,omitempty"`
	TranscodingContainer       string            `json:"TranscodingContainer,omitempty"`
	DirectStreamURL            string            `json:"DirectStreamUrl,omitempty"`
	// HasSegments tells apps to ask /MediaSegments for intros and credits.
	HasSegments bool `json:"HasSegments"`

	version *domain.Version
	file    *domain.MediaFile
	streams []*domain.Stream
}

// Jellyfin's names for subtitle formats.
var jfSubCodecs = map[string]string{
	"subrip": "srt", "hdmv_pgs_subtitle": "PGSSUB", "dvd_subtitle": "dvdsub", "dvb_subtitle": "dvbsub",
	"webvtt": "webvtt", "ass": "ass", "ssa": "ssa", "mov_text": "mov_text",
}

// orderedStreams puts a file's tracks in Jellyfin's order: the file's own
// streams by index, then subtitle files next to it. A stream's position is
// its Jellyfin index.
func orderedStreams(list []*domain.Stream) []*domain.Stream {
	var out []*domain.Stream
	for _, st := range list {
		if st.Kind == "video" || st.Kind == "audio" || st.Kind == "subtitle" {
			out = append(out, st)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].External != out[j].External {
			return !out[i].External
		}
		return out[i].Index < out[j].Index
	})
	return out
}

func langName(code string) string {
	if code == "" || code == "und" {
		return "Unknown"
	}
	return strings.ToUpper(code[:1]) + code[1:]
}

func streamDto(i int, st *domain.Stream) *jfMediaStream {
	m := &jfMediaStream{Codec: st.Codec, Language: st.Language, Title: st.Title, Profile: st.Profile, IsDefault: st.Default,
		IsForced: st.Forced, IsExternal: st.External, Index: i, BitRate: st.Bitrate, BitDepth: st.BitDepth,
		PixelFormat: st.PixFmt, ColorTransfer: st.ColorTransfer, ColorPrimaries: st.ColorPrimaries, Channels: st.Channels,
		ChannelLayout: st.ChannelLayout, SampleRate: st.SampleRate, AverageFrameRate: st.FrameRate, RealFrameRate: st.FrameRate,
		stream: st}
	if st.Level != nil {
		l := float64(*st.Level)
		m.Level = &l
	}
	switch st.Kind {
	case "video":
		m.Type = "Video"
		if st.Width != nil {
			m.Width = *st.Width
		}
		if st.Height != nil {
			m.Height = *st.Height
		}
		m.IsAVC = st.Codec == "h264"
		m.VideoRange, m.VideoRangeType = "SDR", "SDR"
		switch st.HDRFormat {
		case "":
		case "Dolby Vision":
			m.VideoRange, m.VideoRangeType = "HDR", "DOVI"
		case "HLG":
			m.VideoRange, m.VideoRangeType = "HDR", "HLG"
		default:
			m.VideoRange, m.VideoRangeType = "HDR", "HDR10"
		}
		res := ""
		switch {
		case m.Height >= 2000:
			res = "4K"
		case m.Height >= 1000:
			res = "1080p"
		case m.Height >= 700:
			res = "720p"
		case m.Height > 0:
			res = strconv.Itoa(m.Height) + "p"
		}
		m.DisplayTitle = strings.TrimSpace(strings.Join([]string{res, strings.ToUpper(st.Codec), m.VideoRangeType}, " "))
	case "audio":
		m.Type = "Audio"
		ch := st.ChannelLayout
		if ch == "" && st.Channels != nil {
			ch = strconv.Itoa(*st.Channels) + " ch"
		}
		parts := []string{langName(st.Language), strings.ToUpper(st.Codec)}
		if ch != "" {
			parts = append(parts, ch)
		}
		if st.Default {
			parts = append(parts, "Default")
		}
		m.DisplayTitle = strings.Join(parts, " - ")
	case "subtitle":
		m.Type = "Subtitle"
		if c, ok := jfSubCodecs[st.Codec]; ok {
			m.Codec = c
		}
		m.IsTextSubtitleStream = subtitle.IsText(st.Codec)
		m.SupportsExternalStream = m.IsTextSubtitleStream
		parts := []string{langName(st.Language)}
		if st.Forced {
			parts = append(parts, "Forced")
		}
		parts = append(parts, strings.ToUpper(m.Codec))
		if st.External {
			parts = append(parts, "External")
		}
		m.DisplayTitle = strings.Join(parts, " - ")
	}
	return m
}

// mediaSources lists an item's versions as Jellyfin media sources: each
// version's first present file with its tracks.
func (s *jfServer) mediaSources(ctx context.Context, it *domain.Item, only *string) ([]*jfMediaSource, error) {
	versions, err := s.Store.Media().ListVersions(ctx, it.ID)
	if err != nil {
		return nil, err
	}
	var out []*jfMediaSource
	for _, v := range versions {
		if only != nil && *only != "" && fromJFID(*only) != v.ID {
			continue
		}
		files, err := s.Store.Media().ListFilesByVersion(ctx, v.ID)
		if err != nil {
			return nil, err
		}
		var f *domain.MediaFile
		for _, cand := range files {
			if cand.MissingSince == nil {
				f = cand
				break
			}
		}
		if f == nil {
			continue
		}
		streams, err := s.Store.Media().ListStreams(ctx, f.ID)
		if err != nil {
			return nil, err
		}
		ordered := orderedStreams(streams)
		name := strings.TrimSpace(v.Label + " " + v.Edition)
		if name == "" {
			name = it.Title
		}
		src := &jfMediaSource{Protocol: "File", ID: jfID(v.ID), Type: "Default", Container: f.Container, Size: f.Size, Name: name,
			ETag: f.ContentHash, ReadAtNativeFramerate: false, SupportsTranscoding: s.Playback != nil && s.Playback.FFmpeg != "",
			SupportsDirectStream: true, SupportsDirectPlay: true, SupportsProbing: true, VideoType: "VideoFile",
			MediaStreams: []*jfMediaStream{}, MediaAttachments: []any{}, Formats: []string{}, Bitrate: f.Bitrate,
			RequiredHTTPHeaders: map[string]string{}, version: v, file: f, streams: ordered}
		if src.Container == "" {
			src.Container = v.Container
		}
		if ms, err := s.Store.Playback().Markers(ctx, v.ID); err == nil && len(ms) > 0 {
			src.HasSegments = true
		}
		dur := f.DurationMs
		if dur == nil {
			dur = v.DurationMs
		}
		if dur != nil {
			t := msToTicks(*dur)
			src.RunTimeTicks = &t
		}
		for i, st := range ordered {
			m := streamDto(i, st)
			src.MediaStreams = append(src.MediaStreams, m)
			if m.Type == "Audio" && src.DefaultAudioStreamIndex == nil && st.Default {
				ix := i
				src.DefaultAudioStreamIndex = &ix
			}
			if m.Type == "Subtitle" && src.DefaultSubtitleStreamIndex == nil && st.Default && st.Forced {
				ix := i
				src.DefaultSubtitleStreamIndex = &ix
			}
		}
		if src.DefaultAudioStreamIndex == nil {
			for i, m := range src.MediaStreams {
				if m.Type == "Audio" {
					ix := i
					src.DefaultAudioStreamIndex = &ix
					break
				}
			}
		}
		if src.DefaultSubtitleStreamIndex == nil {
			none := -1
			src.DefaultSubtitleStreamIndex = &none
		}
		out = append(out, src)
	}
	return out, nil
}

// ── device profiles ──────────────────────────────────────────────────────

type jfDeviceProfile struct {
	MaxStreamingBitrate int64 `json:"MaxStreamingBitrate"`
	DirectPlayProfiles  []struct {
		Container  string `json:"Container"`
		AudioCodec string `json:"AudioCodec"`
		VideoCodec string `json:"VideoCodec"`
		Type       string `json:"Type"`
	} `json:"DirectPlayProfiles"`
	TranscodingProfiles []struct {
		Container  string `json:"Container"`
		Type       string `json:"Type"`
		VideoCodec string `json:"VideoCodec"`
		AudioCodec string `json:"AudioCodec"`
		Protocol   string `json:"Protocol"`
	} `json:"TranscodingProfiles"`
	SubtitleProfiles []struct {
		Format string `json:"Format"`
		Method string `json:"Method"`
	} `json:"SubtitleProfiles"`
}

var jfCodecNames = map[string]string{"h265": "hevc", "x265": "hevc", "avc": "h264", "x264": "h264", "mpeg2": "mpeg2video",
	"dca": "dts", "pcm": "pcm_s16le"}

var jfContainerNames = map[string]string{"matroska": "mkv", "mpegts": "ts", "m2ts": "ts", "m4v": "mp4", "mov": "mp4"}

func splitCodecs(s string, names map[string]string) []string {
	var out []string
	for _, c := range strings.Split(strings.ToLower(s), ",") {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if n, ok := names[c]; ok {
			c = n
		}
		out = append(out, c)
	}
	return out
}

// toProfile turns an app's device profile into Muncher's. Codecs it lists
// are taken as playable at any profile and level, with up to 8 audio
// channels and 10-bit HDR video: the app's own player has the final word.
func (p *jfDeviceProfile) toProfile(name string) *decision.Profile {
	out := &decision.Profile{Name: name, Video: map[string]decision.VideoCaps{}, Audio: map[string]decision.AudioCaps{},
		AudioTrackSwitch: true}
	found := false
	for _, d := range p.DirectPlayProfiles {
		if !strings.EqualFold(d.Type, "Video") {
			continue
		}
		found = true
		for _, c := range splitCodecs(d.Container, jfContainerNames) {
			if !slices.Contains(out.Containers, c) {
				out.Containers = append(out.Containers, c)
			}
		}
		for _, c := range splitCodecs(d.VideoCodec, jfCodecNames) {
			out.Video[c] = decision.VideoCaps{MaxBitDepth: 10, HDR: []string{"HDR10", "HDR10+", "HLG", "Dolby Vision"}}
		}
		for _, c := range splitCodecs(d.AudioCodec, jfCodecNames) {
			out.Audio[c] = decision.AudioCaps{MaxChannels: 8}
		}
	}
	for _, t := range p.TranscodingProfiles {
		if !strings.EqualFold(t.Type, "Video") || !strings.EqualFold(t.Protocol, "hls") {
			continue
		}
		out.HLSVideo = append(out.HLSVideo, splitCodecs(t.VideoCodec, jfCodecNames)...)
		out.HLSAudio = append(out.HLSAudio, splitCodecs(t.AudioCodec, jfCodecNames)...)
	}
	if len(out.HLSVideo) == 0 {
		out.HLSVideo = []string{"h264"}
	}
	if len(out.HLSAudio) == 0 {
		out.HLSAudio = []string{"aac"}
	}
	for _, c := range out.HLSVideo {
		if _, ok := out.Video[c]; !ok {
			out.Video[c] = decision.VideoCaps{MaxBitDepth: 8}
		}
	}
	for _, c := range out.HLSAudio {
		if _, ok := out.Audio[c]; !ok {
			out.Audio[c] = decision.AudioCaps{MaxChannels: 2}
		}
	}
	for _, sp := range p.SubtitleProfiles {
		f := strings.ToLower(sp.Format)
		m := strings.ToLower(sp.Method)
		switch {
		case (f == "srt" || f == "subrip" || f == "vtt" || f == "webvtt" || f == "ass" || f == "ssa") && (m == "external" || m == "embed"):
			out.TextSubtitles = true
		case (f == "pgssub" || f == "pgs" || f == "dvdsub" || f == "vobsub") && m == "embed":
			out.ImageSubtitles = true
		}
	}
	if !found {
		return nil
	}
	return out
}

// ── PlaybackInfo ─────────────────────────────────────────────────────────

type jfPlaybackInfoReq struct {
	UserID              string           `json:"UserId"`
	MaxStreamingBitrate *int64           `json:"MaxStreamingBitrate"`
	StartTimeTicks      *int64           `json:"StartTimeTicks"`
	AudioStreamIndex    *int             `json:"AudioStreamIndex"`
	SubtitleStreamIndex *int             `json:"SubtitleStreamIndex"`
	MediaSourceID       string           `json:"MediaSourceId"`
	EnableDirectPlay    *bool            `json:"EnableDirectPlay"`
	EnableDirectStream  *bool            `json:"EnableDirectStream"`
	EnableTranscoding   *bool            `json:"EnableTranscoding"`
	DeviceProfile       *jfDeviceProfile `json:"DeviceProfile"`
}

func intParam(r *http.Request, name string, body *int) *int {
	if v := jfQuery(r, name); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return &n
		}
	}
	return body
}

func int64Param(r *http.Request, name string, body *int64) *int64 {
	if v := jfQuery(r, name); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return &n
		}
	}
	return body
}

func boolParam(r *http.Request, name string, body *bool) bool {
	if b := jfQueryBool(r, name); b != nil {
		return *b
	}
	return body == nil || *body
}

// streamURL is where an app fetches a file as it is.
func streamURL(itemID, sourceID, token string) string {
	return "/Videos/" + jfID(itemID) + "/stream?static=true&MediaSourceId=" + sourceID + "&api_key=" + url.QueryEscape(token)
}

func (s *jfServer) jfPlaybackInfo(w http.ResponseWriter, r *http.Request) {
	it, ok := s.visibleItem(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	if it.Kind == domain.ItemTrack || it.Kind == domain.ItemAudiobook {
		s.audioPlaybackInfo(w, r, it)
		return
	}
	if !it.Kind.Playable() {
		jfError(w, http.StatusBadRequest, "Not playable")
		return
	}
	var req jfPlaybackInfoReq
	if r.Method == http.MethodPost {
		if err := decodeJF(r, &req); err != nil {
			jfError(w, http.StatusBadRequest, "Invalid request")
			return
		}
	}
	msid := jfQuery(r, "MediaSourceId")
	if msid == "" {
		msid = req.MediaSourceID
	}
	ctx := r.Context()
	sources, err := s.mediaSources(ctx, it, &msid)
	if err != nil {
		s.Log.Error("media sources", "err", err)
		jfError(w, http.StatusInternalServerError, "Error")
		return
	}
	if len(sources) == 0 {
		jfJSON(w, http.StatusOK, map[string]any{"MediaSources": []any{}, "ErrorCode": "NoCompatibleStream"})
		return
	}
	p := &jfPlay{userID: s.user(r).ID, itemID: it.ID, audio: -1, sub: -1}
	if v := intParam(r, "AudioStreamIndex", req.AudioStreamIndex); v != nil {
		p.audio = *v
	}
	if v := intParam(r, "SubtitleStreamIndex", req.SubtitleStreamIndex); v != nil {
		p.sub = *v
	}
	if v := int64Param(r, "MaxStreamingBitrate", req.MaxStreamingBitrate); v != nil && *v > 0 {
		p.maxRate = *v
	}
	if v := int64Param(r, "StartTimeTicks", req.StartTimeTicks); v != nil && *v > 0 {
		p.startMs = ticksToMs(*v)
	}
	if req.DeviceProfile != nil {
		p.profile = req.DeviceProfile.toProfile(parseJFAuth(r).Client)
		if p.profile != nil && p.profile.Validate() != nil {
			p.profile = nil
		}
		if p.maxRate == 0 && req.DeviceProfile.MaxStreamingBitrate > 0 {
			p.maxRate = req.DeviceProfile.MaxStreamingBitrate
		}
	}
	allowDirect := boolParam(r, "EnableDirectPlay", req.EnableDirectPlay) && boolParam(r, "EnableDirectStream", req.EnableDirectStream)
	allowTranscode := boolParam(r, "EnableTranscoding", req.EnableTranscoding)
	p.versionID = sources[0].version.ID
	s.newPlay(p)
	token := parseJFAuth(r).Token

	for _, src := range sources {
		direct := allowDirect
		if p.profile != nil {
			plan := decision.Decide(decision.FromStreams(src.file, src.streams), p.profile, s.decisionRequest(r, p, src))
			direct = direct && plan.Method == decision.Direct
		}
		if !src.SupportsTranscoding && !direct {
			direct = allowDirect // nothing else to offer
		}
		if src.file.Container == probe.DiscContainer {
			direct = false // a Blu-ray disc is only played converted
		}
		if decision.OverCeiling(decision.FromStreams(src.file, src.streams), ceilingFor(s.user(r), forwarded.Local(r))) {
			direct = false // above what the admin allows this person
		}
		src.SupportsDirectPlay, src.SupportsDirectStream = direct, direct
		if direct {
			src.DirectStreamURL = streamURL(it.ID, src.ID, token)
		} else if allowTranscode && src.SupportsTranscoding {
			q := url.Values{"MediaSourceId": {src.ID}, "PlaySessionId": {p.id}, "api_key": {token}}
			src.TranscodingURL = "/Videos/" + jfID(it.ID) + "/master.m3u8?" + q.Encode()
			src.TranscodingSubProtocol, src.TranscodingContainer = "hls", "mp4"
		}
		// Text subtitles are fetched separately; picture subtitles stay in a
		// file played as it is and are drawn into a converted stream.
		for _, m := range src.MediaStreams {
			if m.Type != "Subtitle" {
				continue
			}
			switch {
			case m.IsTextSubtitleStream:
				m.DeliveryMethod = "External"
				m.DeliveryURL = fmt.Sprintf("/Videos/%s/%s/Subtitles/%d/0/Stream.vtt?api_key=%s", jfID(it.ID), src.ID, m.Index,
					url.QueryEscape(token))
			case direct:
				m.DeliveryMethod = "Embed"
			default:
				m.DeliveryMethod = "Encode"
			}
		}
	}
	jfJSON(w, http.StatusOK, map[string]any{"MediaSources": sources, "PlaySessionId": p.id})
}

// decisionRequest translates the app's track choices for the decision.
func (s *jfServer) decisionRequest(r *http.Request, p *jfPlay, src *jfMediaSource) decision.Request {
	req := decision.Request{AudioIndex: -1, MaxBitrate: p.maxRate, Ceiling: ceilingFor(s.user(r), forwarded.Local(r))}
	if p.audio >= 0 && p.audio < len(src.streams) && src.streams[p.audio].Kind == "audio" {
		req.AudioIndex = src.streams[p.audio].Index
	}
	if p.sub >= 0 && p.sub < len(src.streams) && src.streams[p.sub].Kind == "subtitle" {
		req.SubtitleID = src.streams[p.sub].ID
	}
	return req
}

// ── streams ──────────────────────────────────────────────────────────────

func (s *jfServer) jfVideo(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(r.PathValue("file"))
	switch {
	case name == "stream" || strings.HasPrefix(name, "stream."):
		s.jfStream(w, r)
	case name == "master.m3u8" || name == "main.m3u8":
		s.jfMaster(w, r)
	default:
		jfError(w, http.StatusNotFound, "Not found")
	}
}

// jfStream sends the file as it is, with range requests.
func (s *jfServer) jfStream(w http.ResponseWriter, r *http.Request) {
	it, ok := s.visibleItem(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	msid := jfQuery(r, "MediaSourceId")
	sources, err := s.mediaSources(r.Context(), it, &msid)
	if err != nil || len(sources) == 0 {
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	fh, _, f, err := s.openSafe(r, sources[0].file.ID)
	if err != nil {
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	defer fh.Close()
	if !s.streamAllowed(r, s.user(r), f) {
		jfError(w, http.StatusForbidden, "Forbidden")
		return
	}
	st, err := fh.Stat()
	if err != nil || !st.Mode().IsRegular() { // a Blu-ray folder is only played converted
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	if mt, ok := mimeTypes[f.Container]; ok {
		w.Header().Set("Content-Type", mt)
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("Accept-Ranges", "bytes")
	http.ServeContent(w, r, "", st.ModTime(), fh)
}

// jfMaster starts (or resumes) the HLS stream of a play announced by
// PlaybackInfo, or of one the app describes in the query.
func (s *jfServer) jfMaster(w http.ResponseWriter, r *http.Request) {
	it, ok := s.visibleItem(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	u := s.user(r)
	p := s.play(u.ID, jfQuery(r, "PlaySessionId"))
	if p == nil || p.itemID != it.ID {
		p = &jfPlay{userID: u.ID, itemID: it.ID, audio: jfQueryInt(r, "AudioStreamIndex", -1), sub: jfQueryInt(r, "SubtitleStreamIndex", -1)}
		if v := jfQuery(r, "VideoBitrate"); v != "" {
			p.maxRate, _ = strconv.ParseInt(v, 10, 64)
		}
		if v := jfQuery(r, "StartTimeTicks"); v != "" {
			t, _ := strconv.ParseInt(v, 10, 64)
			p.startMs = ticksToMs(t)
		}
		s.newPlay(p)
	}
	token := parseJFAuth(r).Token
	if p.sessionID == "" || s.Playback.HLS.Get(p.sessionID) == nil {
		if err := s.startHLS(r, it, p); err != nil {
			switch {
			case errors.Is(err, playback.ErrNoFFmpeg):
				jfError(w, http.StatusServiceUnavailable, err.Error())
			case errors.Is(err, hls.ErrBusy):
				w.Header().Set("Retry-After", "30")
				jfError(w, http.StatusServiceUnavailable, err.Error())
			case errors.Is(err, db.ErrNotFound):
				jfError(w, http.StatusNotFound, "Not found")
			default:
				s.Log.Error("jellyfin stream", "item", it.ID, "err", err)
				jfError(w, http.StatusInternalServerError, "Playback could not start")
			}
			return
		}
	}
	sess := s.Playback.HLS.Get(p.sessionID)
	if sess == nil || !s.sessionAllowed(r.Context(), sess) {
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	base := "hls/" + p.sessionID + "/"
	servePlaylist(w, rewritePlaylist(sess.Master(), base, token))
}

// rewritePlaylist points a session's relative URIs at the compatible
// routes and adds the token: apps fetch the parts without headers.
func rewritePlaylist(body []byte, prefix, token string) []byte {
	lines := strings.Split(string(body), "\n")
	q := "?api_key=" + url.QueryEscape(token)
	for i, l := range lines {
		switch {
		case l == "" || strings.HasPrefix(l, "#EXT-X-MAP:"):
			if strings.HasPrefix(l, "#EXT-X-MAP:") {
				lines[i] = strings.Replace(l, `URI="init.mp4"`, `URI="`+prefix+`init.mp4`+q+`"`, 1)
			}
		case strings.HasPrefix(l, "#"):
		default:
			lines[i] = prefix + l + q
		}
	}
	return []byte(strings.Join(lines, "\n"))
}

func (s *jfServer) startHLS(r *http.Request, it *domain.Item, p *jfPlay) error {
	ctx := r.Context()
	only := jfQuery(r, "MediaSourceId")
	if only == "" {
		only = p.versionID
	}
	sources, err := s.mediaSources(ctx, it, &only)
	if err != nil {
		return err
	}
	if len(sources) == 0 {
		return db.ErrNotFound
	}
	src := sources[0]
	input, _, err := s.safeFile(r, src.file.ID)
	if err != nil {
		return db.ErrNotFound
	}
	// The app asked for a stream: never answer "play the file".
	prof := p.profile
	if prof == nil {
		prof, _ = decision.BuiltIn("generic")
	}
	streamOnly := *prof
	streamOnly.Containers = nil
	dreq := s.decisionRequest(r, p, src)
	req := playback.StartRequest{User: s.user(r), DeviceID: principal(r).Token.DeviceID, Client: parseJFAuth(r).Client,
		IP: clientIP(r), Item: it, Version: src.version, File: src.file, Input: input, Roots: s.libraryRoots(r, src.file.LibraryID), StartMs: p.startMs,
		Profile: &streamOnly, MaxRate: p.maxRate, Ceiling: dreq.Ceiling}
	if dreq.AudioIndex >= 0 {
		req.AudioID = src.streams[p.audio].ID
	}
	if dreq.SubtitleID != "" {
		st := src.streams[p.sub]
		req.Subtitle = st
		if st.External && !subtitle.IsText(st.Codec) {
			if filepath.Dir(st.ExternalPath) != filepath.Dir(src.file.Path) {
				return db.ErrNotFound
			}
			if req.SubPath, err = s.resolveInLibrary(r, src.file.LibraryID, st.ExternalPath); err != nil {
				return db.ErrNotFound
			}
		}
	}
	started, err := s.Playback.Start(ctx, req)
	if err != nil {
		return err
	}
	s.mu.Lock()
	p.sessionID, p.playID, p.versionID = started.SessionID, started.PlayID, src.version.ID
	s.mu.Unlock()
	return nil
}

// jfHLS serves a session's playlists and parts.
func (s *jfServer) jfHLS(w http.ResponseWriter, r *http.Request) {
	sess := s.Playback.HLS.Get(r.PathValue("sid"))
	if sess == nil || sess.Params.UserID != s.user(r).ID || sess.Params.ItemID != fromJFID(r.PathValue("id")) || !s.sessionAllowed(r.Context(), sess) {
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	name := r.PathValue("name")
	switch {
	case name == "master.m3u8":
		servePlaylist(w, rewritePlaylist(sess.Master(), "", parseJFAuth(r).Token))
	case name == "main.m3u8":
		servePlaylist(w, rewritePlaylist(sess.Playlist(), "", parseJFAuth(r).Token))
	case name == "init.mp4":
		path, err := sess.Init(r.Context())
		s.serveChunk(w, r, path, err)
	case strings.HasPrefix(name, "c") && strings.HasSuffix(name, ".m4s"):
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "c"), ".m4s"))
		if err != nil {
			jfError(w, http.StatusNotFound, "Not found")
			return
		}
		path, err := sess.Chunk(r.Context(), n)
		s.serveChunk(w, r, path, err)
	default:
		jfError(w, http.StatusNotFound, "Not found")
	}
}

// jfSubtitle serves a text subtitle as WebVTT, by its Jellyfin index.
func (s *jfServer) jfSubtitle(w http.ResponseWriter, r *http.Request) {
	it, ok := s.visibleItem(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	msid := r.PathValue("msid")
	sources, err := s.mediaSources(r.Context(), it, &msid)
	if err != nil || len(sources) == 0 {
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	idx, err := strconv.Atoi(r.PathValue("index"))
	src := sources[0]
	if err != nil || idx < 0 || idx >= len(src.streams) || src.streams[idx].Kind != "subtitle" {
		jfError(w, http.StatusNotFound, "Not found")
		return
	}
	s.serveVTT(w, r, src.streams[idx])
}

func (s *jfServer) jfStopEncoding(w http.ResponseWriter, r *http.Request) {
	if p := s.play(s.user(r).ID, jfQuery(r, "PlaySessionId")); p != nil && p.sessionID != "" {
		s.Playback.HLS.Stop(p.sessionID)
		s.mu.Lock()
		p.sessionID = ""
		s.mu.Unlock()
	}
	w.WriteHeader(http.StatusNoContent)
}

// ── progress reports ─────────────────────────────────────────────────────

type jfPlayState struct {
	ItemID        string `json:"ItemId"`
	MediaSourceID string `json:"MediaSourceId"`
	PlaySessionID string `json:"PlaySessionId"`
	PositionTicks *int64 `json:"PositionTicks"`
	PlayMethod    string `json:"PlayMethod"`
	IsPaused      bool   `json:"IsPaused"`
}

// reportedPlay finds the play a report is about, or makes one for apps
// that play without asking PlaybackInfo first.
func (s *jfServer) reportedPlay(r *http.Request, st jfPlayState) *jfPlay {
	u := s.user(r)
	if p := s.play(u.ID, st.PlaySessionID); p != nil {
		return p
	}
	id := fromJFID(st.ItemID)
	if vis, err := s.Store.Items().Visible(r.Context(), u.ID, id); err != nil || !vis {
		return nil
	}
	key := "item:" + u.ID + ":" + id
	s.mu.Lock()
	p := s.plays[key]
	if p == nil {
		p = &jfPlay{id: key, userID: u.ID, itemID: id, audio: -1, sub: -1, used: time.Now()}
		s.plays[key] = p
	}
	s.mu.Unlock()
	return p
}

func (s *jfServer) readPlayState(w http.ResponseWriter, r *http.Request) (jfPlayState, *jfPlay, bool) {
	var st jfPlayState
	if err := decodeJF(r, &st); err != nil {
		jfError(w, http.StatusBadRequest, "Invalid request")
		return st, nil, false
	}
	if st.ItemID == "" {
		st.ItemID = jfQuery(r, "ItemId")
	}
	p := s.reportedPlay(r, st)
	if p == nil {
		w.WriteHeader(http.StatusNoContent)
		return st, nil, false
	}
	return st, p, true
}

func (s *jfServer) savePosition(r *http.Request, p *jfPlay, st jfPlayState) {
	if st.PositionTicks == nil {
		return
	}
	if _, err := library.ReportProgress(r.Context(), s.Store, p.userID, p.itemID, ticksToMs(*st.PositionTicks), 0); err != nil &&
		!errors.Is(err, library.ErrNotPlayable) {
		s.Log.Warn("jellyfin progress", "err", err)
	}
}

func (s *jfServer) jfPlaying(w http.ResponseWriter, r *http.Request) {
	st, p, ok := s.readPlayState(w, r)
	if !ok {
		return
	}
	if p.playID == "" {
		// Played as a file: record it in the history.
		method := "direct"
		if strings.EqualFold(st.PlayMethod, "Transcode") {
			method = "transcode"
		}
		play := &domain.Play{UserID: p.userID, ItemID: p.itemID, VersionID: p.versionID, DeviceID: principal(r).Token.DeviceID,
			Method: method, TranscodeReasons: "[]", Backend: "direct", Client: parseJFAuth(r).Client, IP: clientIP(r)}
		if st.PositionTicks != nil {
			play.StartPositionMs = ticksToMs(*st.PositionTicks)
		}
		if play.VersionID == "" {
			if vs, err := s.Store.Media().ListVersions(r.Context(), p.itemID); err == nil && len(vs) > 0 {
				play.VersionID = vs[0].ID
			}
		}
		if play.VersionID != "" {
			if err := s.Store.Playback().StartPlay(r.Context(), play); err == nil {
				s.mu.Lock()
				p.playID = play.ID
				s.mu.Unlock()
			}
		}
	}
	s.savePosition(r, p, st)
	w.WriteHeader(http.StatusNoContent)
}

func (s *jfServer) jfProgress(w http.ResponseWriter, r *http.Request) {
	st, p, ok := s.readPlayState(w, r)
	if !ok {
		return
	}
	s.savePosition(r, p, st)
	w.WriteHeader(http.StatusNoContent)
}

func (s *jfServer) jfStopped(w http.ResponseWriter, r *http.Request) {
	st, p, ok := s.readPlayState(w, r)
	if !ok {
		return
	}
	s.savePosition(r, p, st)
	var pos *int64
	if st.PositionTicks != nil {
		ms := ticksToMs(*st.PositionTicks)
		pos = &ms
	}
	if err := s.Playback.Stop(r.Context(), p.userID, p.playID, p.sessionID, pos); err != nil {
		s.Log.Warn("jellyfin stop", "err", err)
	}
	// A song counts as played when enough of it was heard.
	if it, err := s.Store.Items().Get(r.Context(), p.itemID); err == nil && it.Kind == domain.ItemTrack && pos != nil {
		if _, err := library.Listened(r.Context(), s.Store, p.userID, p.itemID, *pos, 0); err != nil {
			s.Log.Warn("jellyfin listened", "err", err)
		}
	}
	s.mu.Lock()
	delete(s.plays, p.id)
	s.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}
