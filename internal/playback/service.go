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

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/playback/decision"
	"muncher/internal/playback/hls"
	"muncher/internal/playback/markers"
	"muncher/internal/playback/transcode"
	"muncher/internal/playback/trickplay"
	"muncher/internal/subtitle"
)

// ErrNoFFmpeg: the file needs converting and FFmpeg is not installed.
var ErrNoFFmpeg = errors.New("this file needs converting for this device, and FFmpeg is not installed on the server")

// Reason added when copied video had to be transcoded after all.
const ReasonKeyframes = "keyframes_unavailable"

// Settings are the admin's playback preferences.
type Settings struct {
	// HWAccel is "auto", "none" or a backend name.
	HWAccel       string `json:"hwaccel"`
	Device        string `json:"device"` // VA-API / Quick Sync render node
	MaxTranscodes int    `json:"maxTranscodes"`
	Trickplay     bool   `json:"trickplay"`
	Markers       bool   `json:"markers"`
}

// DefaultSettings are used until an admin changes them.
var DefaultSettings = Settings{HWAccel: "auto", Device: "/dev/dri/renderD128", MaxTranscodes: 3, Trickplay: true, Markers: true}

const settingsKey = "playback.settings"

// Validate checks settings from an admin.
func (s Settings) Validate() error {
	switch transcode.Backend(s.HWAccel) {
	case "auto", "none", transcode.NVENC, transcode.QSV, transcode.VAAPI, transcode.VideoToolbox:
	default:
		return fmt.Errorf("unknown hardware acceleration %q", s.HWAccel)
	}
	if s.Device != "" && (!strings.HasPrefix(s.Device, "/dev/dri/") || strings.Contains(s.Device, "..")) {
		return errors.New("the device must be a /dev/dri render node")
	}
	if s.MaxTranscodes < 0 || s.MaxTranscodes > 64 {
		return errors.New("simultaneous transcodes must be 0 (no limit) to 64")
	}
	return nil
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
	raw, err := s.Store.Settings().Get(ctx, settingsKey)
	switch {
	case errors.Is(err, db.ErrNotFound):
	case err != nil:
		return st, err
	default:
		if err := json.Unmarshal([]byte(raw), &st); err != nil {
			return DefaultSettings, nil
		}
	}
	s.mu.Lock()
	s.settings = &st
	s.mu.Unlock()
	s.HLS.MaxTranscodes = st.MaxTranscodes
	return st, nil
}

// SaveSettings stores settings.
func (s *Service) SaveSettings(ctx context.Context, st Settings) error {
	if err := st.Validate(); err != nil {
		return err
	}
	raw, _ := json.Marshal(st)
	if err := s.Store.Settings().Set(ctx, settingsKey, string(raw)); err != nil {
		return err
	}
	s.mu.Lock()
	s.settings = &st
	s.mu.Unlock()
	s.HLS.MaxTranscodes = st.MaxTranscodes
	return nil
}

// Detect tests the hardware backends and remembers the result.
func (s *Service) Detect(ctx context.Context) *transcode.Detection {
	st, _ := s.LoadSettings(ctx)
	d := transcode.Detect(ctx, s.FFmpeg, st.Device, s.HLS.Root)
	s.mu.Lock()
	s.detection = d
	s.mu.Unlock()
	var ok []string
	for _, b := range d.Backends {
		if b.Encode {
			ok = append(ok, string(b.Backend))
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

// Hardware is the encoder transcodes use now.
func (s *Service) Hardware(ctx context.Context) transcode.Hardware {
	st, _ := s.LoadSettings(ctx)
	d := s.Detection()
	if d == nil || st.HWAccel == "none" {
		return transcode.Hardware{Backend: transcode.Software}
	}
	if st.HWAccel == "auto" {
		return d.Best(st.Device)
	}
	return d.Hardware(transcode.Backend(st.HWAccel), st.Device)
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
	Input    string // the file's checked real path
	AudioID  string // stream id; "" for the default
	Subtitle *domain.Stream
	SubPath  string // checked real path of an external subtitle to burn
	StartMs  int64
	Profile  *decision.Profile
	MaxRate  int64
	Force    bool
	MaxWidth int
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
	dreq := decision.Request{AudioIndex: -1, MaxBitrate: req.MaxRate, ForceTranscode: req.Force, MaxWidth: req.MaxWidth}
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
			Input: req.Input, Src: src, Duration: duration, StartAt: float64(req.StartMs) / 1000,
			ExternalSubtitle: req.SubPath,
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
		p.Hardware = s.Hardware(ctx)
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

// AnalyseLibrary makes markers for every season (shows) or movie of a library.
func (s *Service) AnalyseLibrary(ctx context.Context, libraryID string, progress func(float64)) error {
	lib, err := s.Store.Libraries().Get(ctx, libraryID)
	if err != nil {
		return err
	}
	var top []*domain.ItemCard
	for off := 0; ; off += 200 {
		page, err := s.Store.Items().TopCards(ctx, "", lib.ID, db.SortAdded, "", 200, off)
		if err != nil {
			return err
		}
		top = append(top, page...)
		if len(page) < 200 {
			break
		}
	}
	for i, c := range top {
		if err := ctx.Err(); err != nil {
			return err
		}
		if c.Kind == domain.ItemShow { // shows by season; movies one by one (mixed libraries hold both)
			seasons, err := s.Store.Metadata().Children(ctx, c.ID)
			if err != nil {
				return err
			}
			for _, season := range seasons {
				if err := s.Markers.AnalyseSeason(ctx, season.ID); err != nil && s.Log != nil {
					s.Log.Warn("marker detection failed", "season", season.ID, "err", err)
				}
			}
		} else if err := s.Markers.AnalyseItem(ctx, c.ID); err != nil && s.Log != nil {
			s.Log.Warn("marker detection failed", "item", c.ID, "err", err)
		}
		if progress != nil {
			progress(float64(i+1) / float64(len(top)))
		}
	}
	return nil
}

// SessionGone reports whether an error means the session no longer exists.
func SessionGone(err error) bool { return errors.Is(err, hls.ErrNoSession) }
