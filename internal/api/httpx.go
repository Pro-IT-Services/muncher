// Package api serves Muncher's HTTP API and the embedded web interface.
package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"

	"muncher/internal/forwarded"
	"muncher/internal/metadata"
)

const maxJSONBody = 1 << 20 // 1 MiB

// apiError is the error body every endpoint returns.
type apiError struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	var e apiError
	e.Error.Code, e.Error.Message = code, msg
	writeJSON(w, status, e)
}

// decodeJSON reads a size-limited JSON body that must match dst exactly.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if !isJSON(r) {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "send application/json")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge, "too_large", "request body too large")
			return false
		}
		writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON: "+err.Error())
		return false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "bad_request", "unexpected data after JSON body")
		return false
	}
	return true
}

func isJSON(r *http.Request) bool {
	ct := r.Header.Get("Content-Type")
	return ct == "application/json" || strings.HasPrefix(ct, "application/json;")
}

// clientIP returns the caller's address. Behind a trusted reverse proxy
// (MUNCHER_TRUSTED_PROXIES) the forwarded package has already put the
// visitor's address in RemoteAddr; X-Forwarded-For from anyone else is
// never read.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func isUnsafe(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

// ── middleware ───────────────────────────────────────────────────────────

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// Common wraps a handler with panic recovery, security headers, cross-site
// request checks and request logging.
func Common(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		defer func() {
			if p := recover(); p != nil {
				log.Error("panic serving request", "path", r.URL.Path, "panic", p, "stack", string(debug.Stack()))
				if rec.status == 0 {
					writeError(rec, http.StatusInternalServerError, "internal", "internal server error")
				}
			}
			if strings.HasPrefix(r.URL.Path, "/api/") {
				log.Info("request", "method", r.Method, "path", r.URL.Path, "status", rec.status,
					"ms", time.Since(start).Milliseconds(), "ip", clientIP(r))
			}
		}()

		h := rec.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		// Casting loads Google's Cast script, only when an admin turned it on.
		// WebAssembly (libass, for styled subtitles) may be compiled; script
		// text never is evaluated.
		scripts := "script-src 'self' 'wasm-unsafe-eval'; "
		if castOn.Load() {
			scripts = "script-src 'self' 'wasm-unsafe-eval' https://www.gstatic.com; "
		}
		h.Set("Content-Security-Policy", "default-src 'self'; "+scripts+"img-src 'self' data: blob: "+providerImages+"; "+
			"media-src 'self' blob:; style-src 'self' 'unsafe-inline'; connect-src 'self'; "+
			"frame-ancestors 'none'; base-uri 'self'; form-action 'self'")

		api := strings.HasPrefix(r.URL.Path, "/api/")
		cross := crossOrigin(r)
		app := cross && appOrigin(r)
		if api {
			h.Add("Vary", "Origin")
		}
		// Apps that are web pages from another origin (the Samsung TV app runs
		// from its own package, file://) may read the API, but never with
		// credentials: a cookie session is not usable from another origin, only
		// a bearer token the app holds. Only the app origins are answered, so a
		// website a person happens to visit cannot use a server on their
		// network through their browser. Casts answer their own preflights.
		if api && app && !strings.HasPrefix(r.URL.Path, "/api/v1/cast/") {
			h.Set("Access-Control-Allow-Origin", "*")
			h.Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges, Retry-After")
			if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
				h.Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PUT, PATCH, DELETE")
				h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Range")
				h.Set("Access-Control-Max-Age", "600")
				rec.WriteHeader(http.StatusNoContent)
				return
			}
		}
		// Cross-site request protection: a browser always sends Origin on
		// cross-origin unsafe requests, and it must name this host, unless it is
		// an app origin and the request cannot ride on a browser's session (see
		// crossOriginAllowed).
		if isUnsafe(r.Method) && api && cross && !(app && crossOriginAllowed(r)) {
			writeError(rec, http.StatusForbidden, "cross_origin", "cross-origin request refused")
			return
		}
		next.ServeHTTP(rec, r)
	})
}

// providerImages may be shown directly (posters of match candidates).
var providerImages = metadata.ImageOrigin()

// crossOrigin reports a request a browser made for a page from another origin.
func crossOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	return o != "" && !sameOrigin(o, r)
}

// appOrigins are the origins of apps that are web pages from elsewhere: file://
// (a packaged TV app; a website cannot send it) and those the admin lists in
// MUNCHER_APP_ORIGINS. "null" is never one: sandboxed frames send it.
var appOrigins atomic.Pointer[map[string]bool]

// SetAppOrigins sets the app origins besides file://, each exactly as a browser
// sends it ("https://tv.example.com"); entries may hold several, comma separated.
func SetAppOrigins(list []string) {
	m := map[string]bool{"file://": true}
	for _, s := range list {
		for _, o := range strings.Split(s, ",") {
			if o = strings.ToLower(strings.TrimSpace(o)); o != "" && o != "null" {
				m[o] = true
			}
		}
	}
	appOrigins.Store(&m)
}

func appOrigin(r *http.Request) bool {
	o := strings.ToLower(r.Header.Get("Origin"))
	if m := appOrigins.Load(); m != nil {
		return (*m)[o]
	}
	return o == "file://"
}

// crossOriginAllowed lists the unsafe requests an app origin may make. A
// bearer token in a header is something a hostile page cannot attach (only
// an app that holds the token can), and when it is present the session
// cookie is ignored (tokenFrom). Starting and polling a device code and
// signing in with a password create no session in the browser: sign-in from
// another origin gets the token in its answer, never a cookie (login).
// Setup is never allowed from another origin: it needs no sign-in (and no
// setup token from the server's own computer), so a made-up bearer header
// proves nothing there. Other routes that skip sign-in (invites, single
// sign-on, hooks) pass with a made-up bearer header too; that is harmless,
// since no cookie is ever sent or set across origins, and only app origins
// get this far.
func crossOriginAllowed(r *http.Request) bool {
	if strings.HasPrefix(r.URL.Path, "/api/v1/setup/") {
		return false
	}
	if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		return true
	}
	switch r.URL.Path {
	case "/api/v1/auth/device/start", "/api/v1/auth/device/poll", "/api/v1/auth/login":
		return true
	}
	return false
}

func sameOrigin(origin string, r *http.Request) bool {
	return strings.EqualFold(origin, forwarded.Scheme(r)+"://"+r.Host)
}
