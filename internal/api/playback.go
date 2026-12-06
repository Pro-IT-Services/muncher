package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/playback"
	"muncher/internal/playback/decision"
	"muncher/internal/playback/hls"
	"muncher/internal/playback/markers"
	"muncher/internal/playback/transcode"
	"muncher/internal/playback/trickplay"
	"muncher/internal/probe"
	"muncher/internal/subtitle"
)

type startPlaybackRequest struct {
	VersionID        string            `json:"versionId"`
	FileID           string            `json:"fileId"`
	AudioStreamID    string            `json:"audioStreamId"`
	SubtitleStreamID string            `json:"subtitleStreamId"`
	StartMs          int64             `json:"startMs"`
	Profile          *decision.Profile `json:"profile"`
	ProfileName      string            `json:"profileName"`
	MaxBitrate       int64             `json:"maxBitrate"`
	MaxWidth         int               `json:"maxWidth"`
	// Quality is a level of the quality list (original, 1080p, 720p, 720p-low,
	// 480p); it replaces maxBitrate and maxWidth. Leave all three out to get
	// the person's default for this connection.
	Quality        string `json:"quality"`
	ForceTranscode bool   `json:"forceTranscode"`
}

type markerJSON struct {
	Kind       string  `json:"kind"`
	StartMs    int64   `json:"startMs"`
	EndMs      int64   `json:"endMs"`
	Source     string  `json:"source"`
	Confidence float64 `json:"confidence"`
}

type trickplayJSON struct {
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	IntervalMs int64  `json:"intervalMs"`
	Cols       int    `json:"cols"`
	Rows       int    `json:"rows"`
	Count      int    `json:"count"`
	URL        string `json:"url"` // {n} is the sheet number
}

// startPlayback decides how to play a file and starts a stream if needed.
func (s *server) startPlayback(w http.ResponseWriter, r *http.Request) {
	var req startPlaybackRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	item, err := s.Store.Items().Get(ctx, r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get item", err)
		return
	}
	if !item.Kind.Playable() {
		writeError(w, http.StatusUnprocessableEntity, "not_playable", "only movies and episodes can be played")
		return
	}
	prof, ok := s.profileFor(w, req)
	if !ok {
		return
	}
	if req.StartMs < 0 || req.MaxBitrate < 0 || req.MaxWidth < 0 || req.MaxWidth > 7680 {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid limits")
		return
	}

	run, ok := s.beginPlayback(w, r, item, req, prof)
	if !ok {
		return
	}
	started, version, file, start := run.started, run.version, run.file, run.start
	plan := started.Plan
	out := map[string]any{
		"playId": started.PlayID, "method": plan.Method, "reasons": nonNilStrings(plan.Reasons), "backend": started.Backend,
		"durationMs": int64(started.Duration * 1000), "versionId": version.ID, "fileId": file.ID,
		"quality": run.quality,
	}
	if plan.Method == decision.Direct {
		out["url"] = "/api/v1/files/" + file.ID + "/stream"
		out["hls"] = false
	} else {
		out["sessionId"] = started.SessionID
		out["url"] = "/api/v1/playback/" + started.SessionID + "/master.m3u8"
		out["hls"] = true
	}
	if plan.Video != nil {
		out["video"] = map[string]any{"codec": plan.Video.Codec, "width": plan.Video.Width, "height": plan.Video.Height,
			"bitrate": plan.Video.Bitrate, "toneMap": plan.Video.ToneMap}
	}
	if plan.Audio.Index >= 0 {
		out["audio"] = map[string]any{"copy": plan.Audio.Copy, "codec": plan.Audio.Codec, "channels": plan.Audio.Channels}
	}
	if start.Subtitle != nil {
		sub := map[string]any{"id": start.Subtitle.ID, "mode": plan.Subtitle.Mode}
		if plan.Subtitle.Mode == decision.SubVTT {
			sub["url"] = "/api/v1/streams/" + start.Subtitle.ID + "/subtitle.vtt"
			if subtitle.IsStyled(start.Subtitle.Codec) {
				// Players that run libass draw it as made: signs, positions,
				// animation and the file's own fonts.
				sub["assUrl"] = "/api/v1/streams/" + start.Subtitle.ID + "/subtitle.ass"
				sub["fontsUrl"] = "/api/v1/streams/" + start.Subtitle.ID + "/fonts"
			}
		}
		out["subtitle"] = sub
	}
	ms, err := s.Store.Playback().Markers(ctx, version.ID)
	if err != nil {
		s.internalError(w, "markers", err)
		return
	}
	mj := []markerJSON{}
	for _, m := range ms {
		mj = append(mj, markerJSON{m.Kind, m.StartMs, m.EndMs, m.Source, m.Confidence})
	}
	out["markers"] = mj
	if tp, err := s.Store.Playback().Trickplay(ctx, version.ID); err == nil {
		for _, t := range tp {
			if t.ThumbCount > 0 && t.FileID == file.ID {
				out["trickplay"] = trickplayJSON{t.Width, t.Height, t.IntervalMs, t.TileCols, t.TileRows, t.ThumbCount,
					"/api/v1/versions/" + version.ID + "/trickplay/" + strconv.Itoa(t.Width) + "/{n}.jpg"}
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) profileFor(w http.ResponseWriter, req startPlaybackRequest) (*decision.Profile, bool) {
	if req.Profile != nil {
		if err := req.Profile.Validate(); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
			return nil, false
		}
		return req.Profile, true
	}
	name := req.ProfileName
	if name == "" {
		name = "generic"
	}
	p, ok := decision.BuiltIn(name)
	if !ok {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "unknown profile "+name+"; known: "+strings.Join(decision.BuiltInKeys(), ", "))
		return nil, false
	}
	return p, true
}

func clientName(r *http.Request) string {
	ua := r.UserAgent()
	if len(ua) > 120 {
		ua = ua[:120]
	}
	return ua
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (s *server) stopPlayback(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PlayID     string `json:"playId"`
		SessionID  string `json:"sessionId"`
		PositionMs *int64 `json:"positionMs"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	p := principal(r)
	if req.SessionID != "" {
		if sess := s.Playback.HLS.Get(req.SessionID); sess != nil && sess.Params.UserID != p.User.ID {
			writeError(w, http.StatusNotFound, "not_found", "no such session")
			return
		}
	}
	endCast(p.User.ID, req.PlayID) // a cast's addresses stop working with it
	if err := s.Playback.Stop(r.Context(), p.User.ID, req.PlayID, req.SessionID, req.PositionMs); err != nil {
		s.internalError(w, "stop playback", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// hlsFile serves a session's playlists and chunks.
func (s *server) hlsFile(w http.ResponseWriter, r *http.Request) {
	sess := s.Playback.HLS.Get(r.PathValue("id"))
	p := principal(r)
	if sess == nil || (sess.Params.UserID != p.User.ID && !p.User.Role.IsAdmin()) || !s.sessionAllowed(r.Context(), sess) {
		writeError(w, http.StatusNotFound, "not_found", "no such session; start playback again")
		return
	}
	name := r.PathValue("name")
	switch {
	case name == "master.m3u8":
		body := sess.Master()
		// Apple's players show the I-frame video's pictures while the viewer scrubs;
		// other players get the plain playlist.
		if strings.Contains(r.UserAgent(), "AppleCoreMedia") {
			if set := s.iframes(r.Context(), sess); set != nil {
				body = append(body, fmt.Sprintf("#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=%d,RESOLUTION=%dx%d,CODECS=\"%s\",URI=\"iframes.m3u8\"\n",
					set.Bandwidth(), set.Width, set.Height, trickplay.IFrameCodecs)...)
			}
		}
		servePlaylist(w, body)
	case name == "iframes.m3u8" || name == "iframes.mp4":
		set := s.iframes(r.Context(), sess)
		if set == nil {
			writeError(w, http.StatusNotFound, "not_found", "no previews for this video")
			return
		}
		if name == "iframes.m3u8" {
			servePlaylist(w, set.Playlist("iframes.mp4"))
		} else {
			s.serveChunk(w, r, set.Path, nil)
		}
	case name == "main.m3u8":
		servePlaylist(w, sess.Playlist())
	case name == "init.mp4":
		path, err := sess.Init(r.Context())
		s.serveChunk(w, r, path, err)
	case strings.HasPrefix(name, "c") && strings.HasSuffix(name, ".m4s"):
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "c"), ".m4s"))
		if err != nil {
			writeError(w, http.StatusNotFound, "not_found", "no such part")
			return
		}
		path, err := sess.Chunk(r.Context(), n)
		s.serveChunk(w, r, path, err)
	default:
		writeError(w, http.StatusNotFound, "not_found", "no such part")
	}
}

// sessionChecks remembers when each session's title was last found visible
// to the session's owner.
var sessionChecks sync.Map // session ID → time.Time

// sessionAllowed checks, at most every 30 seconds, that the session's owner
// may still see its title (a library grant removed, an age limit lowered),
// and stops the session when not.
func (s *server) sessionAllowed(ctx context.Context, sess *hls.Session) bool {
	if t, ok := sessionChecks.Load(sess.ID); ok && time.Since(t.(time.Time)) < 30*time.Second {
		return true
	}
	ok, err := s.Store.Items().Visible(ctx, sess.Params.UserID, sess.Params.ItemID)
	if err != nil {
		s.Log.Warn("session access check", "session", sess.ID, "err", err)
		return false
	}
	if !ok {
		sessionChecks.Delete(sess.ID)
		s.Playback.HLS.Stop(sess.ID)
		return false
	}
	sessionChecks.Store(sess.ID, time.Now())
	// Forget sessions that have ended.
	sessionChecks.Range(func(k, _ any) bool {
		if s.Playback.HLS.Get(k.(string)) == nil {
			sessionChecks.Delete(k)
		}
		return true
	})
	return true
}

// iframes is the I-frame video of the session's file, when it has thumbnails.
func (s *server) iframes(ctx context.Context, sess *hls.Session) *trickplay.IFrameSet {
	if s.Playback.Trick == nil {
		return nil
	}
	tps, err := s.Store.Playback().Trickplay(ctx, sess.Params.VersionID)
	if err != nil {
		return nil
	}
	for _, t := range tps {
		if t.ThumbCount > 0 && t.FileID == sess.Params.FileID {
			set, err := s.Playback.Trick.IFrames(ctx, t)
			if err != nil {
				if !errors.Is(err, trickplay.ErrNoVideo) && !errors.Is(err, context.Canceled) {
					s.Log.Warn("i-frame video failed", "version", t.VersionID, "err", err)
				}
				return nil
			}
			return set
		}
	}
	return nil
}

func servePlaylist(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}

func (s *server) serveChunk(w http.ResponseWriter, r *http.Request, path string, err error) {
	switch {
	case errors.Is(err, hls.ErrNoSession):
		writeError(w, http.StatusNotFound, "not_found", "no such part")
		return
	case errors.Is(err, hls.ErrChunkTimeout):
		writeError(w, http.StatusGatewayTimeout, "timeout", "the stream is not ready yet")
		return
	case errors.Is(err, context.Canceled):
		return
	case err != nil:
		s.Log.Warn("stream part failed", "err", err)
		writeError(w, http.StatusInternalServerError, "stream_failed", "the stream failed")
		return
	}
	f, err := os.Open(path)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "no such part")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "no such part")
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, "", st.ModTime(), f)
}

func (s *server) trickplaySheet(w http.ResponseWriter, r *http.Request) {
	width, err := strconv.Atoi(r.PathValue("width"))
	n, err2 := strconv.Atoi(strings.TrimSuffix(r.PathValue("sheet"), ".jpg"))
	if err != nil || err2 != nil || !strings.HasSuffix(r.PathValue("sheet"), ".jpg") {
		writeError(w, http.StatusNotFound, "not_found", "no such image")
		return
	}
	path, err := s.Playback.Trick.Sheet(r.PathValue("id"), width, n)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "no such image")
		return
	}
	f, err := os.Open(path)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "no such image")
		return
	}
	defer f.Close()
	st, _ := f.Stat()
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "", st.ModTime(), f)
}

// ── admin ────────────────────────────────────────────────────────────────

type sessionJSON struct {
	hls.Info
	ItemTitle string `json:"itemTitle"`
	Username  string `json:"username"`
}

func (s *server) listPlaybackSessions(w http.ResponseWriter, r *http.Request) {
	out := []sessionJSON{}
	for _, in := range s.Playback.HLS.List() {
		sj := sessionJSON{Info: in}
		if it, err := s.Store.Items().Get(r.Context(), in.ItemID); err == nil {
			sj.ItemTitle = it.Title
		}
		if u, err := s.Store.Users().Get(r.Context(), in.UserID); err == nil {
			sj.Username = u.Username
		}
		if sj.Reasons == nil {
			sj.Reasons = []string{}
		}
		out = append(out, sj)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) stopPlaybackSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.Playback.HLS.Get(id) == nil {
		writeError(w, http.StatusNotFound, "not_found", "no such session")
		return
	}
	s.Playback.HLS.Stop(id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) playbackHistory(w http.ResponseWriter, r *http.Request) {
	limit, ok := queryLimit(w, r, 50, 500)
	if !ok {
		return
	}
	plays, err := s.Store.Playback().RecentPlays(r.Context(), limit)
	if err != nil {
		s.internalError(w, "play history", err)
		return
	}
	type playJSON struct {
		ID            string     `json:"id"`
		ItemID        string     `json:"itemId"`
		ItemTitle     string     `json:"itemTitle"`
		Username      string     `json:"username"`
		StartedAt     time.Time  `json:"startedAt"`
		StoppedAt     *time.Time `json:"stoppedAt,omitempty"`
		EndPositionMs *int64     `json:"endPositionMs,omitempty"`
		Method        string     `json:"method"`
		Reasons       rawJSON    `json:"reasons"`
		Backend       string     `json:"backend"`
		Client        string     `json:"client"`
	}
	titles, users := map[string]string{}, map[string]string{}
	out := make([]playJSON, 0, len(plays))
	for _, p := range plays {
		if _, ok := titles[p.ItemID]; !ok {
			if it, err := s.Store.Items().Get(r.Context(), p.ItemID); err == nil {
				titles[p.ItemID] = it.Title
			}
		}
		if _, ok := users[p.UserID]; !ok {
			if u, err := s.Store.Users().Get(r.Context(), p.UserID); err == nil {
				users[p.UserID] = u.Username
			}
		}
		out = append(out, playJSON{p.ID, p.ItemID, titles[p.ItemID], users[p.UserID], p.StartedAt, p.StoppedAt,
			p.EndPositionMs, p.Method, rawJSON(p.TranscodeReasons), p.Backend, p.Client})
	}
	writeJSON(w, http.StatusOK, out)
}

// rawJSON embeds stored JSON as it is.
type rawJSON string

func (r rawJSON) MarshalJSON() ([]byte, error) {
	if r == "" {
		return []byte("[]"), nil
	}
	return []byte(r), nil
}

func (s *server) playbackSettingsJSON(r *http.Request) (map[string]any, error) {
	st, err := s.Playback.LoadSettings(r.Context())
	if err != nil {
		return nil, err
	}
	first := s.Playback.Hardware(r.Context())
	out := map[string]any{"settings": st, "current": first.Backend, "currentDevice": first.Name,
		"fingerprinting": markers.Available(r.Context(), s.Playback.FFmpeg),
		// The FFmpeg in use came with Muncher (release downloads) or from the system.
		"ffmpegBundled": probe.IsBundled(s.Playback.FFmpeg)}
	if d := s.Playback.Detection(); d != nil {
		out["detection"] = d
		// The devices in the order streams try them, with how each is used.
		set := map[string]playback.DeviceSetting{}
		for _, ds := range st.Devices {
			set[ds.ID] = ds
		}
		type deviceJSON struct {
			transcode.DeviceStatus
			Enabled    bool `json:"enabled"`
			MaxStreams int  `json:"maxStreams"`
			Streams    int  `json:"streams"` // converting now
		}
		devices := []deviceJSON{}
		for _, dev := range d.Ranked(st.Policy().Order) {
			ds, ok := set[dev.ID]
			devices = append(devices, deviceJSON{DeviceStatus: dev, Enabled: !ok || ds.Enabled, MaxStreams: ds.MaxStreams,
				Streams: s.Playback.HLS.Using(dev.ID)})
		}
		out["devices"] = devices
	}
	return out, nil
}

func (s *server) getPlaybackSettings(w http.ResponseWriter, r *http.Request) {
	out, err := s.playbackSettingsJSON(r)
	if err != nil {
		s.internalError(w, "playback settings", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) putPlaybackSettings(w http.ResponseWriter, r *http.Request) {
	var st playback.Settings
	if !decodeJSON(w, r, &st) {
		return
	}
	if err := s.Playback.SaveSettings(r.Context(), st); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	p := principal(r)
	s.Activity.Add(r.Context(), p.User.ID, "info", "settings.playback", "Playback settings changed by "+p.User.Username, nil)
	s.getPlaybackSettings(w, r)
}

func (s *server) detectHardware(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	s.Playback.Detect(ctx)
	s.getPlaybackSettings(w, r)
}

func (s *server) setMarker(w http.ResponseWriter, r *http.Request) {
	var req struct {
		StartMs int64 `json:"startMs"`
		EndMs   int64 `json:"endMs"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	kind := r.PathValue("kind")
	switch kind {
	case domain.MarkerIntro, domain.MarkerCredits, domain.MarkerRecap, domain.MarkerPreview:
	default:
		writeError(w, http.StatusUnprocessableEntity, "invalid", "kind must be intro, credits, recap or preview")
		return
	}
	v, err := s.Store.Media().GetVersion(r.Context(), r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get version", err)
		return
	}
	if req.StartMs < 0 || req.EndMs <= req.StartMs || (v.DurationMs != nil && req.EndMs > *v.DurationMs+1000) {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "the marker must lie within the video and end after it starts")
		return
	}
	m := &domain.Marker{VersionID: v.ID, Kind: kind, StartMs: req.StartMs, EndMs: req.EndMs, Source: domain.MarkerManual,
		Confidence: 1, Detail: "set by " + principal(r).User.Username}
	if err := s.Store.InTx(r.Context(), func(tx db.Repos) error {
		// A manual marker replaces whatever was there.
		if err := tx.Playback().DeleteMarker(r.Context(), v.ID, kind); err != nil {
			return err
		}
		return tx.Playback().SetMarker(r.Context(), m)
	}); err != nil {
		s.internalError(w, "set marker", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) deleteMarker(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.Playback().DeleteMarker(r.Context(), r.PathValue("id"), r.PathValue("kind")); err != nil {
		s.internalError(w, "delete marker", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// playbackRun is a started playback.
type playbackRun struct {
	started *playback.Started
	version *domain.Version
	file    *domain.MediaFile
	start   playback.StartRequest
	// quality is the level the stream was started at, after the ceiling.
	quality string
}

// beginPlayback picks the version and part, checks the tracks and starts
// playback for the profile; ok is false after answering with an error.
func (s *server) beginPlayback(w http.ResponseWriter, r *http.Request, item *domain.Item, req startPlaybackRequest, prof *decision.Profile) (*playbackRun, bool) {
	ctx := r.Context()
	p := principal(r)
	// The version and the file (part) to play.
	versions, err := s.Store.Media().ListVersions(ctx, item.ID)
	if err != nil {
		s.internalError(w, "versions", err)
		return nil, false
	}
	var version *domain.Version
	for _, v := range versions {
		if req.VersionID == "" || v.ID == req.VersionID {
			version = v
			break
		}
	}
	if version == nil {
		writeError(w, http.StatusNotFound, "not_found", "no such version")
		return nil, false
	}
	files, err := s.Store.Media().ListFilesByVersion(ctx, version.ID)
	if err != nil {
		s.internalError(w, "files", err)
		return nil, false
	}
	var file *domain.MediaFile
	for _, f := range files {
		if f.MissingSince == nil && (req.FileID == "" || f.ID == req.FileID) {
			file = f
			break
		}
	}
	if file == nil {
		writeError(w, http.StatusNotFound, "not_found", "the file is missing")
		return nil, false
	}
	input, _, err := s.safeFile(r, file.ID)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "file not available")
		return nil, false
	}

	rate, width, quality, ceiling, err := s.qualityFor(r, p.User, req.Quality, req.MaxBitrate, req.MaxWidth)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return nil, false
	}

	start := playback.StartRequest{
		User: principal(r).User, DeviceID: p.Token.DeviceID, Client: clientName(r), IP: clientIP(r),
		Item: item, Version: version, File: file, Input: input, Roots: s.libraryRoots(r, file.LibraryID), AudioID: req.AudioStreamID,
		StartMs: req.StartMs, Profile: prof, MaxRate: rate, Force: req.ForceTranscode, MaxWidth: width, Ceiling: ceiling,
	}
	if req.SubtitleStreamID != "" {
		st, err := s.Store.Media().GetStream(ctx, req.SubtitleStreamID)
		if err != nil || st.FileID != file.ID || st.Kind != "subtitle" {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "that subtitle does not belong to this file")
			return nil, false
		}
		start.Subtitle = st
		if st.External && !subtitle.IsText(st.Codec) {
			// A picture subtitle in a file next to the video, to burn in.
			if filepath.Dir(st.ExternalPath) != filepath.Dir(file.Path) {
				writeError(w, http.StatusForbidden, "forbidden", "subtitle not allowed")
				return nil, false
			}
			if start.SubPath, err = s.resolveInLibrary(r, file.LibraryID, st.ExternalPath); err != nil {
				writeError(w, http.StatusNotFound, "not_found", "subtitle not available")
				return nil, false
			}
		}
	}

	started, err := s.Playback.Start(ctx, start)
	switch {
	case errors.Is(err, playback.ErrNoFFmpeg):
		writeError(w, http.StatusServiceUnavailable, "no_ffmpeg", err.Error())
		return nil, false
	case errors.Is(err, hls.ErrBusy):
		w.Header().Set("Retry-After", "30")
		writeError(w, http.StatusServiceUnavailable, "busy", err.Error())
		return nil, false
	case err != nil:
		s.Log.Error("start playback", "item", item.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "playback_failed", "playback could not start")
		return nil, false
	}

	return &playbackRun{started: started, version: version, file: file, start: start, quality: quality}, true
}
