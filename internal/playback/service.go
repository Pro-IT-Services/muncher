// Package playback starts and stops playback: it decides how a file reaches
// a client, runs HLS sessions when it cannot be played as it is, records
// play history, and looks after thumbnails, markers and hardware settings.
package playback

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/playback/decision"
	"muncher/internal/playback/hls"
	"muncher/internal/playback/markers"
	"muncher/internal/playback/transcode"
	"muncher/internal/playback/trickplay"
	"muncher/internal/probe"
	"muncher/internal/subtitle"
)

// ErrNoFFmpeg: the file needs converting and FFmpeg is not installed.
var ErrNoFFmpeg = errors.New("this file needs converting for this device, and FFmpeg is not installed on the server")

// Reason added when copied video had to be transcoded after all.
const ReasonKeyframes = "keyframes_unavailable"

// Settings are the admin's playback preferences.
type Settings struct {
	// HWAccel is "auto", "none" or a backend name.
	HWAccel string `json:"hwaccel"`
	// Device was the one render node used before devices were found by
	// themselves; it is no longer used.
	Device        string `json:"device,omitempty"`
	MaxTranscodes int    `json:"maxTranscodes"`
	Trickplay     bool   `json:"trickplay"`
	Markers       bool   `json:"markers"`
	// Devices is the admin's order of the graphics devices, with the ones
	// switched off and their stream limits. Devices not listed follow in
	// the automatic order (cards first, then built-in graphics, fastest
	// first).
	Devices []DeviceSetting `json:"devices"`
	// Subtitles is how text subtitles look unless a viewer chose otherwise.
	Subtitles SubtitleStyle `json:"subtitles"`
	// Segments is how intros and credits are found (Markers turns it on).
	Segments SegmentSettings `json:"segments"`
}

// DeviceSetting is how one graphics device is used.
type DeviceSetting struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
	// MaxStreams is the most streams it converts at once; 0 is no limit.
	// When it is full, the next device takes new streams.
	MaxStreams int `json:"maxStreams"`
}

// Policy is the settings as the transcode package uses them.
func (s Settings) Policy() transcode.Policy {
	p := transcode.Policy{Backend: s.HWAccel, Off: map[string]bool{}, Limit: map[string]int{}}
	for _, d := range s.Devices {
		p.Order = append(p.Order, d.ID)
		if !d.Enabled {
			p.Off[d.ID] = true
		}
		if d.MaxStreams > 0 {
			p.Limit[d.ID] = d.MaxStreams
		}
	}
	return p
}

// DefaultSettings are used until an admin changes them.
// Limits on FFmpeg-backed streams (copies and conversions): on the whole
// server, and per user (each device has one stream at a time).
const (
	maxSessions = 32
	maxPerUser  = 6
)

var DefaultSettings = Settings{HWAccel: "auto", MaxTranscodes: 3, Trickplay: true, Markers: true, Devices: []DeviceSetting{},
	Subtitles: DefaultSubtitleStyle, Segments: DefaultSegmentSettings}

const settingsKey = "playback.settings"

// Validate checks settings from an admin.
func (s Settings) Validate() error {
	switch transcode.Backend(s.HWAccel) {
	case "auto", "none", transcode.NVENC, transcode.QSV, transcode.VAAPI, transcode.VideoToolbox, transcode.AMF, transcode.V4L2:
	default:
		return fmt.Errorf("unknown hardware acceleration %q", s.HWAccel)
	}
	if s.Device != "" && (!strings.HasPrefix(s.Device, "/dev/dri/") || strings.Contains(s.Device, "..")) {
		return errors.New("the device must be a /dev/dri render node")
	}
	if len(s.Devices) > 32 {
		return errors.New("at most 32 devices")
	}
	seen := map[string]bool{}
	for _, d := range s.Devices {
		if d.ID == "" || len(d.ID) > 100 || seen[d.ID] {
			return errors.New("each device needs its own id")
		}
		seen[d.ID] = true
		if d.MaxStreams < 0 || d.MaxStreams > 64 {
			return errors.New("a device's simultaneous streams must be 0 (no limit) to 64")
		}
	}
	if s.MaxTranscodes < 0 || s.MaxTranscodes > 64 {
		return errors.New("simultaneous transcodes must be 0 (no limit) to 64")
	}
	if err := s.Segments.Validate(); err != nil {
		return err
	}
	return s.Subtitles.Validate()
}

// Service is the playback module.
type Service struct {
	Store    db.Store
	Log      *slog.Logger
	FFmpeg   string
	FFprobe  string
	CacheDir string
	HLS      *hls.Manager
	Subs     *subtitle.Extractor
	Trick    *trickplay.Generator
	Markers  *markers.Detector
	// Activity tells background analysis whether anyone is watching.
	Activity *Activity

	segState  atomic.Value // what background analysis is doing
	mu        sync.Mutex
	detection *transcode.Detection
	settings  *Settings
}

// LoadSettings returns the stored settings or the defaults.
func (s *Service) LoadSettings(ctx context.Context) (Settings, error) {
	s.mu.Lock()
	if s.settings != nil {
		defer s.mu.Unlock()
		return *s.settings, nil
	}
	s.mu.Unlock()
	st := DefaultSettings
	st.Devices = []DeviceSetting{}
	raw, err := s.Store.Settings().Get(ctx, settingsKey)
	switch {
	case errors.Is(err, db.ErrNotFound):
	case err != nil:
		return st, err
	default:
		if err := json.Unmarshal([]byte(raw), &st); err != nil {
			return DefaultSettings, nil
		}
		// Saved before subtitles had a look of their own.
		if st.Subtitles.Size == 0 {
			st.Subtitles = DefaultSubtitleStyle
		}
	}
	s.mu.Lock()
	s.settings = &st
	s.mu.Unlock()
	s.HLS.MaxTranscodes = st.MaxTranscodes
	s.HLS.MaxSessions, s.HLS.MaxPerUser = maxSessions, maxPerUser
	return st, nil
}

// SaveSettings stores settings.
func (s *Service) SaveSettings(ctx context.Context, st Settings) error {
	// Clients that do not know the subtitle look or the segment settings
	// leave them out: keep them.
	if st.Subtitles == (SubtitleStyle{}) || st.Segments == (SegmentSettings{}) {
		cur, err := s.LoadSettings(ctx)
		if err != nil {
			return err
		}
		if st.Subtitles == (SubtitleStyle{}) {
			st.Subtitles = cur.Subtitles
		}
		if st.Segments == (SegmentSettings{}) {
			st.Segments = cur.Segments
		}
	}
	if st.Segments.WhileWatching == "" {
		st.Segments.WhileWatching = DefaultSegmentSettings.WhileWatching
	}
	if err := st.Validate(); err != nil {
		return err
	}
	if st.Devices == nil {
		st.Devices = []DeviceSetting{}
	}
	raw, _ := json.Marshal(st)
	if err := s.Store.Settings().Set(ctx, settingsKey, string(raw)); err != nil {
		return err
	}
	s.mu.Lock()
	s.settings = &st
	s.mu.Unlock()
	s.HLS.MaxTranscodes = st.MaxTranscodes
	s.HLS.MaxSessions, s.HLS.MaxPerUser = maxSessions, maxPerUser
	return nil
}

// Detect finds the graphics devices, tests them and remembers the result.
func (s *Service) Detect(ctx context.Context) *transcode.Detection {
	d := transcode.Detect(ctx, s.FFmpeg, s.HLS.Root)
	s.mu.Lock()
	s.detection = d
	s.mu.Unlock()
	var ok []string
	for _, dev := range d.Devices {
		for _, r := range dev.Results {
			if r.Encode {
				ok = append(ok, fmt.Sprintf("%s (%s)", dev.Name, r.Backend))
			}
		}
	}
	if s.Log != nil {
		s.Log.Info("hardware transcoding checked", "working", ok)
	}
	return d
}

// Detection is the last hardware test, nil before the first.
func (s *Service) Detection() *transcode.Detection {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.detection
}

// Hardware is the first choice for converting video now (before a
// source's codec is known).
func (s *Service) Hardware(ctx context.Context) transcode.Hardware {
	if opts := s.options(ctx); len(opts) > 0 {
		return opts[0]
	}
	return transcode.Hardware{Backend: transcode.Software}
}

func (s *Service) options(ctx context.Context) []transcode.Hardware {
	st, _ := s.LoadSettings(ctx)
	return s.Detection().Options(st.Policy())
}

// HardwareFor is where a source video is converted: the first device that
// decodes and encodes it and has room for another stream, then the others
// in turn should it fail, and the processor last.
func (s *Service) HardwareFor(ctx context.Context, v *decision.Video) []transcode.Hardware {
	st, _ := s.LoadSettings(ctx)
	return transcode.Pick(s.Detection().Options(st.Policy()), v, st.Policy(), s.HLS.Using)
}

// StartRequest asks for playback of one file of a version.
type StartRequest struct {
	User     *domain.User
	DeviceID string
	Client   string
	IP       string
	Item     *domain.Item
	Version  *domain.Version
	File     *domain.MediaFile
	Input    string   // the file's checked real path
	Roots    []string // its library's folders; FFmpeg reads Input through them
	AudioID  string   // stream id; "" for the default
	Subtitle *domain.Stream
	SubPath  string // checked real path of an external subtitle to burn
	StartMs  int64
	Profile  *decision.Profile
	MaxRate  int64
	Force    bool
	MaxWidth int
	// Ceiling is the quality level the admin allows this person on this
	// connection ("" none); the decision never goes above it.
	Ceiling string
}

// Started is how the client should play.
type Started struct {
	PlayID    string
	SessionID string
	Plan      decision.Plan
	Backend   string
	Duration  float64
}

// Start decides, starts an HLS session if needed, and records the play.
func (s *Service) Start(ctx context.Context, req StartRequest) (*Started, error) {
	streams, err := s.Store.Media().ListStreams(ctx, req.File.ID)
	if err != nil {
		return nil, err
	}
	src := decision.FromStreams(req.File, streams)
	dreq := decision.Request{AudioIndex: -1, MaxBitrate: req.MaxRate, ForceTranscode: req.Force, MaxWidth: req.MaxWidth, Ceiling: req.Ceiling}
	// A Blu-ray disc is always converted: its streams cannot be copied out
	// chunk by chunk (no keyframe index for a whole disc in reasonable time).
	if probe.IsDisc(req.Input) {
		dreq.ForceTranscode = true
	}
	if req.AudioID != "" {
		for _, st := range streams {
			if st.ID == req.AudioID && st.Kind == "audio" {
				dreq.AudioIndex = st.Index
			}
		}
	}
	if req.Subtitle != nil {
		dreq.SubtitleID = req.Subtitle.ID
	}
	plan := decision.Decide(src, req.Profile, dreq)
	duration := 0.0
	switch {
	case req.File.DurationMs != nil:
		duration = float64(*req.File.DurationMs) / 1000
	case req.Version.DurationMs != nil:
		duration = float64(*req.Version.DurationMs) / 1000
	}
	out := &Started{Plan: plan, Duration: duration, Backend: "direct"}

	if plan.Method != decision.Direct {
		if s.FFmpeg == "" {
			return nil, ErrNoFFmpeg
		}
		if duration <= 0 {
			return nil, errors.New("the file's length is unknown; it cannot be streamed until it has been analysed")
		}
		p := hls.Params{
			UserID: req.User.ID, ItemID: req.Item.ID, VersionID: req.Version.ID, FileID: req.File.ID, DeviceID: req.DeviceID,
			Input: probe.Input(req.Input), Src: src, Duration: duration, StartAt: float64(req.StartMs) / 1000,
			ExternalSubtitle: req.SubPath, Roots: req.Roots,
		}
		if plan.Video == nil && src.Video != nil {
			ix, err := hls.LoadIndex(ctx, s.FFprobe, s.CacheDir, req.File.ID, req.Input)
			if err != nil {
				if s.Log != nil {
					s.Log.Warn("keyframes unavailable; transcoding instead of copying", "file", req.File.ID, "err", err)
				}
				dreq.ForceTranscode = true
				plan = decision.Decide(src, req.Profile, dreq)
				reasons := []string{ReasonKeyframes}
				for _, r := range plan.Reasons {
					if r != decision.ReasonForced {
						reasons = append(reasons, r)
					}
				}
				plan.Reasons = reasons
			} else {
				p.Index = ix
			}
		}
		p.Plan = plan
		chain := s.HardwareFor(ctx, src.Video)
		p.Hardware, p.Fallbacks = chain[0], chain[1:]
		sess, err := s.HLS.Start(p)
		if err != nil {
			return nil, err
		}
		out.Plan, out.SessionID, out.Backend = plan, sess.ID, sess.Info().Backend
	}

	reasons, _ := json.Marshal(nonNil(out.Plan.Reasons))
	play := &domain.Play{
		UserID: req.User.ID, ItemID: req.Item.ID, VersionID: req.Version.ID, DeviceID: req.DeviceID,
		StartPositionMs: req.StartMs, Method: string(out.Plan.Method), TranscodeReasons: string(reasons),
		Backend: out.Backend, Client: req.Client, IP: req.IP,
	}
	if err := s.Store.Playback().StartPlay(ctx, play); err != nil {
		if out.SessionID != "" {
			s.HLS.Stop(out.SessionID)
		}
		return nil, err
	}
	out.PlayID = play.ID
	return out, nil
}

// Stop ends a session (if any) and closes the user's play-history entry.
func (s *Service) Stop(ctx context.Context, userID, playID, sessionID string, positionMs *int64) error {
	backend := ""
	if sessionID != "" {
		if sess := s.HLS.Get(sessionID); sess != nil {
			backend = sess.Info().Backend
		}
		s.HLS.Stop(sessionID)
	}
	if playID == "" {
		return nil
	}
	if backend == "" {
		backend = "direct"
	}
	return s.Store.Playback().StopPlay(ctx, playID, userID, db.Now(), positionMs, backend)
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// SessionGone reports whether an error means the session no longer exists.
func SessionGone(err error) bool { return errors.Is(err, hls.ErrNoSession) }
