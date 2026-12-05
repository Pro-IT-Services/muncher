package api

// The Jellyfin-compatible API lets apps made for Jellyfin
// sign in, browse and play: Findroid, Swiftfin, Infuse, Jellyfin for
// Android TV. It is written from the public description of Jellyfin's HTTP
// API, answers as Jellyfin 10.10 does, and covers what those apps use. It
// runs on its own port, because the apps expect the API at the root.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"muncher/internal/auth"
	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/recommend"
)

// JellyfinVersion is the Jellyfin release whose API this layer follows.
const JellyfinVersion = "10.10.7"

const keyJellyfinServerID = "jellyfin.server_id"

type jfServer struct {
	*server
	serverID string

	mu    sync.Mutex
	plays map[string]*jfPlay // by PlaySessionId
}

// NewJellyfinHandler returns the Jellyfin-compatible API.
func NewJellyfinHandler(d Deps) (http.Handler, error) {
	if d.Recommend == nil {
		d.Recommend = recommend.New(d.Store, d.Log)
	}
	s := &jfServer{server: &server{Deps: d}, plays: map[string]*jfPlay{}}
	id, err := jellyfinServerID(context.Background(), d.Store)
	if err != nil {
		return nil, err
	}
	s.serverID = id
	return jfCommon(d.Log, s.jfMux()), nil
}

// jfMux registers the routes in lower case (requests are lowered too); a
// GET route also answers HEAD.
func (s *jfServer) jfMux() *http.ServeMux {
	mux := http.NewServeMux()
	for _, rt := range s.jfRoutes() {
		mux.Handle(rt.method+" "+strings.ToLower(rt.path), s.watched(rt.path, rt.h))
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	return mux
}

// JellyfinServerID is this server's stable id as Jellyfin apps see it.
func JellyfinServerID(ctx context.Context, store db.Store) (string, error) {
	return jellyfinServerID(ctx, store)
}

func jellyfinServerID(ctx context.Context, store db.Store) (string, error) {
	raw, err := store.Settings().Get(ctx, keyJellyfinServerID)
	if err == nil {
		var id string
		if json.Unmarshal([]byte(raw), &id) == nil && len(id) == 32 {
			return id, nil
		}
	} else if !errors.Is(err, db.ErrNotFound) {
		return "", err
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := hex.EncodeToString(b)
	v, _ := json.Marshal(id)
	return id, store.Settings().Set(ctx, keyJellyfinServerID, string(v))
}

// jfCommon makes paths case-insensitive (Jellyfin's are), drops an /emby or
// /jellyfin prefix some apps add, and logs and recovers like Common.
func jfCommon(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		path := r.URL.Path
		defer func() {
			if p := recover(); p != nil {
				log.Error("panic serving request", "path", path, "panic", p, "stack", string(debug.Stack()))
				if rec.status == 0 {
					rec.WriteHeader(http.StatusInternalServerError)
				}
			}
			log.Debug("jellyfin request", "method", r.Method, "path", path, "status", rec.status,
				"ms", time.Since(start).Milliseconds())
		}()
		h := rec.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		p := strings.ToLower(path)
		for _, prefix := range []string{"/emby", "/jellyfin", "/mediabrowser"} {
			if p == prefix || strings.HasPrefix(p, prefix+"/") {
				p = strings.TrimPrefix(p, prefix)
			}
		}
		if p == "" {
			p = "/"
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path, r2.URL.RawPath = p, ""
		next.ServeHTTP(rec, r2)
	})
}

// ── requests ─────────────────────────────────────────────────────────────

// jfAuth is what an app says about itself in its Authorization header:
// MediaBrowser Client="…", Device="…", DeviceId="…", Version="…", Token="…".
type jfAuth struct {
	Client, Device, DeviceID, Version, Token string
}

func parseJFAuth(r *http.Request) jfAuth {
	var a jfAuth
	for _, h := range []string{r.Header.Get("Authorization"), r.Header.Get("X-Emby-Authorization")} {
		scheme, rest, ok := strings.Cut(strings.TrimSpace(h), " ")
		if !ok || !(strings.EqualFold(scheme, "MediaBrowser") || strings.EqualFold(scheme, "Emby")) {
			continue
		}
		for _, part := range splitAuthParams(rest) {
			k, v, ok := strings.Cut(part, "=")
			if !ok {
				continue
			}
			v = strings.Trim(strings.TrimSpace(v), `"`)
			if u, err := urlUnescape(v); err == nil {
				v = u
			}
			switch strings.ToLower(strings.TrimSpace(k)) {
			case "client":
				a.Client = v
			case "device":
				a.Device = v
			case "deviceid":
				a.DeviceID = v
			case "version":
				a.Version = v
			case "token":
				a.Token = v
			}
		}
		break
	}
	if a.Token == "" {
		for _, h := range []string{"X-Emby-Token", "X-MediaBrowser-Token"} {
			if v := r.Header.Get(h); v != "" {
				a.Token = v
				break
			}
		}
	}
	if a.Token == "" {
		a.Token = jfQuery(r, "api_key")
	}
	if a.Token == "" {
		a.Token = jfQuery(r, "ApiKey")
	}
	if a.Client == "" {
		a.Client = r.Header.Get("X-Emby-Client")
	}
	if a.DeviceID == "" {
		a.DeviceID = r.Header.Get("X-Emby-Device-Id")
	}
	if a.Device == "" {
		a.Device = r.Header.Get("X-Emby-Device-Name")
	}
	return a
}

// splitAuthParams splits on commas outside quotes.
func splitAuthParams(s string) []string {
	var out []string
	var cur strings.Builder
	quoted := false
	for _, c := range s {
		switch {
		case c == '"':
			quoted = !quoted
			cur.WriteRune(c)
		case c == ',' && !quoted:
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(c)
		}
	}
	return append(out, cur.String())
}

func urlUnescape(s string) (string, error) {
	if !strings.Contains(s, "%") {
		return s, nil
	}
	return url.QueryUnescape(s)
}

func (a jfAuth) device() auth.DeviceInfo {
	return auth.DeviceInfo{ID: a.DeviceID, Name: a.Device, Client: a.Client, ClientVersion: a.Version}
}

// jfQuery reads a query parameter by name, ignoring case like Jellyfin.
func jfQuery(r *http.Request, name string) string {
	q := r.URL.Query()
	if v := q.Get(name); v != "" {
		return v
	}
	for k, vs := range q {
		if strings.EqualFold(k, name) && len(vs) > 0 {
			return vs[0]
		}
	}
	return ""
}

func jfQueryInt(r *http.Request, name string, def int) int {
	if n, err := strconv.Atoi(jfQuery(r, name)); err == nil {
		return n
	}
	return def
}

func jfQueryBool(r *http.Request, name string) *bool {
	switch strings.ToLower(jfQuery(r, name)) {
	case "true", "1":
		b := true
		return &b
	case "false", "0":
		b := false
		return &b
	}
	return nil
}

// jfList splits a comma-separated parameter.
func jfList(r *http.Request, name string) []string {
	v := jfQuery(r, name)
	if v == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// decodeJF reads an optional JSON body; Jellyfin apps send various content
// types and field-name cases, which encoding/json already tolerates.
func decodeJF(r *http.Request, dst any) error {
	if r.Body == nil || r.ContentLength == 0 {
		return nil
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(dst); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func jfJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

// jfError answers like Jellyfin: a status with a short text body.
func jfError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(msg))
}

// jfAuthed checks the token (header, X-Emby-Token or api_key) and puts the
// principal in the context, as the native API does.
func (s *jfServer) jfAuthed(h http.HandlerFunc) http.Handler { return s.jfAuth(h, true) }

// jfSignOut is jfAuthed without the two-factor rule: someone who must turn on
// two-factor sign-in first may still give up the token.
func (s *jfServer) jfSignOut(h http.HandlerFunc) http.Handler { return s.jfAuth(h, false) }

func (s *jfServer) jfAuth(h http.HandlerFunc, twoFactorFirst bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := parseJFAuth(r)
		p, err := s.Auth.Authenticate(r.Context(), a.Token)
		if err != nil {
			if !errors.Is(err, auth.ErrUnauthenticated) {
				s.Log.Error("authentication error", "err", err)
				jfError(w, http.StatusInternalServerError, "Error")
				return
			}
			jfError(w, http.StatusUnauthorized, "Unauthorized")
			return
		}
		// The same rule as Muncher's own API: two-factor sign-in first.
		if twoFactorFirst {
			if must, err := s.mustSetUpTwoFactor(r.Context(), p.User); err != nil {
				s.Log.Error("two-factor requirement", "err", err)
				jfError(w, http.StatusInternalServerError, "Error")
				return
			} else if must {
				jfError(w, http.StatusForbidden, "Turn on two-factor sign-in in your Muncher account first")
				return
			}
		}
		h(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, p)))
	})
}

func (s *jfServer) jfAdmin(h http.HandlerFunc) http.Handler {
	return s.jfAuthed(func(w http.ResponseWriter, r *http.Request) {
		if !principal(r).User.Role.IsAdmin() {
			jfError(w, http.StatusForbidden, "Forbidden")
			return
		}
		// The same rule as Muncher's admin pages.
		if s.needsTwoFactor(r, principal(r).User) {
			jfError(w, http.StatusForbidden, "Turn on two-factor sign-in in your Muncher account first")
			return
		}
		h(w, r)
	})
}

// ── ids and units ────────────────────────────────────────────────────────

// jfID writes an id the way Jellyfin does: 32 hex digits, no dashes.
func jfID(id string) string {
	if id == "" {
		return ""
	}
	return strings.ReplaceAll(id, "-", "")
}

// fromJFID accepts an id with or without dashes.
func fromJFID(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	if len(id) == 32 && !strings.Contains(id, "-") {
		return id[0:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
	}
	return id
}

// Jellyfin measures time in ticks of 100 ns.
const ticksPerMs = 10_000

func msToTicks(ms int64) int64 { return ms * ticksPerMs }

func ticksToMs(t int64) int64 { return t / ticksPerMs }

func jfTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.0000000Z") }

func (s *jfServer) user(r *http.Request) *domain.User { return principal(r).User }
