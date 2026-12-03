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

		// Cross-site request protection: a browser always sends Origin on
		// cross-origin unsafe requests, and it must name this host.
		if isUnsafe(r.Method) && strings.HasPrefix(r.URL.Path, "/api/") {
			if o := r.Header.Get("Origin"); o != "" && !sameOrigin(o, r) {
				writeError(rec, http.StatusForbidden, "cross_origin", "cross-origin request refused")
				return
			}
		}
		next.ServeHTTP(rec, r)
	})
}

// providerImages may be shown directly (posters of match candidates).
var providerImages = metadata.ImageOrigin()

func sameOrigin(origin string, r *http.Request) bool {
	return strings.EqualFold(origin, forwarded.Scheme(r)+"://"+r.Host)
}
