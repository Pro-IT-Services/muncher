package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"muncher/internal/db"
	"muncher/internal/playback/decision"
	"muncher/internal/subtitle"
)

// Casting to a Chromecast: the browser asks Google's Default Media
// Receiver to load an address on this server. The Chromecast has no
// sign-in, so each cast gets a token in its addresses that opens only that
// playback's file or stream and subtitle, for a few hours.

const keyCast = "cast.settings"

// CastSettings switch casting on. It loads Google's Cast script in people's
// browsers, so it is off until an admin turns it on.
type CastSettings struct {
	Enabled bool `json:"enabled"`
	// Address is where a Chromecast reaches this server, e.g.
	// http://192.168.1.10:8585; empty uses the address in the browser.
	Address string `json:"address"`
}

// castOn mirrors the setting for the security headers.
var castOn atomic.Bool

// castKey signs cast tokens. It is made at start-up and made anew when
// casting is switched off: either ends every cast.
var castKey atomic.Pointer[[]byte]

func newCastKey() {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	castKey.Store(&b)
}

func init() { newCastKey() }

// castEnded holds plays whose cast was stopped: their tokens stop working
// at once instead of when they expire. Keyed by user and play, so a user
// can only end their own casts.
var castEnded sync.Map // "user:play" → expiry (Unix seconds)

func endCast(userID, playID string) {
	if !castOn.Load() || len(playID) != 36 || uuid.Validate(playID) != nil {
		return // casting off (every cast has ended) or not a play id
	}
	now := time.Now().Unix()
	castEnded.Store(userID+":"+playID, now+int64(castLifetime/time.Second))
	castEnded.Range(func(k, v any) bool {
		if v.(int64) < now {
			castEnded.Delete(k)
		}
		return true
	})
}

const castLifetime = 6 * time.Hour

type castClaims struct {
	User    string `json:"u"`
	Item    string `json:"i"`
	Play    string `json:"p"`
	File    string `json:"f,omitempty"` // played as it is
	Session string `json:"s,omitempty"` // or an HLS session
	Sub     string `json:"t,omitempty"` // a text subtitle stream
	Expires int64  `json:"e"`
}

func signCast(c castClaims) string {
	b, _ := json.Marshal(c)
	payload := base64.RawURLEncoding.EncodeToString(b)
	m := hmac.New(sha256.New, *castKey.Load())
	m.Write([]byte(payload))
	return payload + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

var errCastToken = errors.New("invalid cast token")

func verifyCast(tok string) (castClaims, error) {
	var c castClaims
	payload, sig, ok := strings.Cut(tok, ".")
	if !ok {
		return c, errCastToken
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return c, errCastToken
	}
	m := hmac.New(sha256.New, *castKey.Load())
	m.Write([]byte(payload))
	if !hmac.Equal(got, m.Sum(nil)) {
		return c, errCastToken
	}
	b, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil || json.Unmarshal(b, &c) != nil || time.Now().Unix() > c.Expires {
		return c, errCastToken
	}
	if _, ended := castEnded.Load(c.User + ":" + c.Play); ended {
		return c, errCastToken
	}
	return c, nil
}

func (s *server) loadCast(ctx context.Context) CastSettings {
	var st CastSettings
	if raw, err := s.Store.Settings().Get(ctx, keyCast); err == nil {
		_ = json.Unmarshal([]byte(raw), &st)
	}
	castOn.Store(st.Enabled)
	return st
}

func (s *server) getCastSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.loadCast(r.Context()))
}

func (s *server) putCastSettings(w http.ResponseWriter, r *http.Request) {
	var st CastSettings
	if !decodeJSON(w, r, &st) {
		return
	}
	st.Address = strings.TrimSuffix(strings.TrimSpace(st.Address), "/")
	if st.Address != "" {
		u, err := url.Parse(st.Address)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" || u.RawQuery != "" {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "the address must look like http://192.168.1.10:8585")
			return
		}
	}
	b, _ := json.Marshal(st)
	if err := s.Store.Settings().Set(r.Context(), keyCast, string(b)); err != nil {
		s.internalError(w, "save cast settings", err)
		return
	}
	if castOn.Swap(st.Enabled) && !st.Enabled {
		newCastKey() // switching off ends every cast
	}
	p := principal(r)
	s.Activity.Add(r.Context(), p.User.ID, "info", "settings.cast", "Casting settings changed by "+p.User.Username, nil)
	writeJSON(w, http.StatusOK, st)
}

// startCast starts playback for a Chromecast and returns where it loads it.
func (s *server) startCast(w http.ResponseWriter, r *http.Request) {
	if !s.loadCast(r.Context()).Enabled {
		writeError(w, http.StatusForbidden, "forbidden", "casting is switched off on this server")
		return
	}
	var req startPlaybackRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	item, err := s.Store.Items().Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.libraryError(w, "get item", err)
		return
	}
	if !item.Kind.Playable() {
		writeError(w, http.StatusUnprocessableEntity, "not_playable", "only movies and episodes can be cast")
		return
	}
	if req.StartMs < 0 || req.MaxBitrate < 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid limits")
		return
	}
	prof, _ := decision.BuiltIn("chromecast")
	req.Profile, req.ProfileName, req.MaxWidth, req.ForceTranscode = nil, "", 0, false
	run, ok := s.beginPlayback(w, r, item, req, prof)
	if !ok {
		return
	}
	plan := run.started.Plan
	c := castClaims{User: principal(r).User.ID, Item: item.ID, Play: run.started.PlayID, Expires: time.Now().Add(castLifetime).Unix()}
	out := map[string]any{"playId": run.started.PlayID, "method": plan.Method, "durationMs": int64(run.started.Duration * 1000)}
	if plan.Method == decision.Direct {
		c.File = run.file.ID
		out["contentType"] = mimeTypes[run.file.Container]
	} else {
		c.Session = run.started.SessionID
		out["sessionId"] = run.started.SessionID
		out["contentType"] = "application/x-mpegurl"
	}
	if run.start.Subtitle != nil && plan.Subtitle.Mode == decision.SubVTT {
		c.Sub = run.start.Subtitle.ID
	}
	tok := signCast(c)
	if c.File != "" {
		out["url"] = "/api/v1/cast/" + tok + "/file"
	} else {
		out["url"] = "/api/v1/cast/" + tok + "/hls/master.m3u8"
	}
	if c.Sub != "" {
		out["subtitleUrl"] = "/api/v1/cast/" + tok + "/subtitle.vtt"
	}
	writeJSON(w, http.StatusOK, out)
}

// castCORS lets the Chromecast's player fetch from this server.
func castCORS(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Headers", "Range, Content-Type")
	h.Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges")
	h.Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
}

// castScoped checks a cast token and that its user may still see the title.
func (s *server) castScoped(h func(http.ResponseWriter, *http.Request, castClaims)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		castCORS(w)
		c, err := verifyCast(r.PathValue("token"))
		if err == nil && !castOn.Load() {
			err = errCastToken // switched off
		}
		if err != nil {
			writeError(w, http.StatusNotFound, "not_found", "this cast has ended")
			return
		}
		u, err := s.Store.Users().Get(r.Context(), c.User)
		if err != nil || u.Disabled {
			writeError(w, http.StatusNotFound, "not_found", "this cast has ended")
			return
		}
		// Two-factor sign-in became required after the cast began.
		if must, err := s.mustSetUpTwoFactor(r.Context(), u); err != nil || must {
			writeError(w, http.StatusNotFound, "not_found", "this cast has ended")
			return
		}
		if vis, err := s.Store.Items().Visible(r.Context(), u.ID, c.Item); err != nil || !vis {
			writeError(w, http.StatusNotFound, "not_found", "this cast has ended")
			return
		}
		h(w, r, c)
	}
}

func (s *server) castPreflight(w http.ResponseWriter, r *http.Request) {
	castCORS(w)
	w.Header().Set("Access-Control-Max-Age", strconv.Itoa(3600))
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) castFile(w http.ResponseWriter, r *http.Request, c castClaims) {
	if c.File == "" {
		writeError(w, http.StatusNotFound, "not_found", "no such file")
		return
	}
	fh, _, f, err := s.openSafe(r, c.File)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "file not available")
		return
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil || !st.Mode().IsRegular() { // a Blu-ray folder is only played converted
		writeError(w, http.StatusNotFound, "not_found", "file not available")
		return
	}
	ct := mimeTypes[f.Container]
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	http.ServeContent(w, r, "", st.ModTime(), fh)
}

func (s *server) castHLS(w http.ResponseWriter, r *http.Request, c castClaims) {
	sess := s.Playback.HLS.Get(c.Session)
	if c.Session == "" || sess == nil || sess.Params.UserID != c.User || !s.sessionAllowed(r.Context(), sess) {
		writeError(w, http.StatusNotFound, "not_found", "this cast has ended")
		return
	}
	name := r.PathValue("name")
	switch {
	case name == "master.m3u8":
		servePlaylist(w, sess.Master())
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

func (s *server) castSubtitle(w http.ResponseWriter, r *http.Request, c castClaims) {
	if c.Sub == "" {
		writeError(w, http.StatusNotFound, "not_found", "no subtitle")
		return
	}
	st, err := s.Store.Media().GetStream(r.Context(), c.Sub)
	if err != nil || !subtitle.IsText(st.Codec) {
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			s.internalError(w, "cast subtitle", err)
			return
		}
		writeError(w, http.StatusNotFound, "not_found", "no subtitle")
		return
	}
	s.serveVTT(w, r, st)
}
