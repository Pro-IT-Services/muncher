package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"muncher/internal/auth"
	"muncher/internal/config"
	"muncher/internal/setup"
)

// SetupDeps are what the setup-mode API needs.
type SetupDeps struct {
	Wizard  *setup.Wizard
	DataDir string
	Version string
	Log     *slog.Logger
	WebUI   http.Handler
}

// NewSetupHandler serves the wizard API and the web interface while the
// server is not yet set up. Every other API call answers 503.
func NewSetupHandler(d SetupDeps) http.Handler {
	mux := http.NewServeMux()
	for _, rt := range setupRoutes(d) {
		mux.Handle(rt.method+" "+rt.path, rt.h)
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusServiceUnavailable, "setup_required", "finish setup first")
	})
	mux.Handle("/", d.WebUI)
	return Common(d.Log, mux)
}

func setupRoutes(d SetupDeps) []route {
	limiter := auth.NewLimiter()
	tokenOK := func(w http.ResponseWriter, r *http.Request, token string) bool {
		ip := clientIP(r)
		if ok, wait := limiter.Allow(ip, "setup"); !ok {
			w.Header().Set("Retry-After", retryAfter(wait))
			writeError(w, http.StatusTooManyRequests, "rate_limited", "too many attempts")
			return false
		}
		if d.Wizard.CheckToken(token) != nil {
			limiter.Fail(ip, "setup")
			writeError(w, http.StatusForbidden, "bad_setup_token", setup.ErrBadToken.Error())
			return false
		}
		return true
	}

	info := func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"name": "Muncher", "version": d.Version, "mode": "setup", "setup": d.Wizard.Status(),
		})
	}

	checkToken := func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Token string `json:"token"`
		}
		if !decodeJSON(w, r, &req) || !tokenOK(w, r, req.Token) {
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}

	testDB := func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Token    string          `json:"token"`
			Database config.Database `json:"database"`
		}
		if !decodeJSON(w, r, &req) || !tokenOK(w, r, req.Token) {
			return
		}
		writeJSON(w, http.StatusOK, setup.TestDatabase(r.Context(), d.DataDir, &req.Database))
	}

	complete := func(w http.ResponseWriter, r *http.Request) {
		var req setup.CompleteRequest
		if !decodeJSON(w, r, &req) || !tokenOK(w, r, req.Token) {
			return
		}
		err := d.Wizard.Complete(r.Context(), req)
		var ve *setup.ValidationError
		switch {
		case err == nil:
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		case errors.As(err, &ve):
			writeError(w, http.StatusUnprocessableEntity, "invalid", ve.Msg)
		case errors.Is(err, setup.ErrAlreadyDone), errors.Is(err, setup.ErrOwnerExists):
			writeError(w, http.StatusConflict, "setup_complete", err.Error())
		default:
			d.Log.Error("setup failed", "err", err)
			writeError(w, http.StatusInternalServerError, "setup_failed", err.Error())
		}
	}

	return []route{
		{"GET", "/api/v1/system/info", http.HandlerFunc(info)},
		{"GET", "/api/v1/openapi.yaml", http.HandlerFunc(serveSpec)},
		{"POST", "/api/v1/setup/token", http.HandlerFunc(checkToken)},
		{"POST", "/api/v1/setup/database/test", http.HandlerFunc(testDB)},
		{"POST", "/api/v1/setup/complete", http.HandlerFunc(complete)},
	}
}

func retryAfter(d time.Duration) string {
	return strconv.Itoa(int(d.Seconds()) + 1)
}
