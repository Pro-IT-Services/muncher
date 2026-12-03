package api

import (
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"muncher/internal/auth"
	"muncher/internal/config"
	"muncher/internal/metadata"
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
		if localCaller(r) {
			return true
		}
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
		tmdb, fanart := metadata.BuiltIn()
		writeJSON(w, http.StatusOK, map[string]any{
			"name": "Muncher", "version": d.Version, "mode": "setup", "setup": d.Wizard.Status(),
			"needsToken":  !localCaller(r),
			"builtInKeys": map[string]bool{"tmdb": tmdb, "fanart": fanart},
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
		if req.Metadata != nil && !checkMetadataChoice(w, r, d.Log, req.Metadata) {
			return
		}
		if localCaller(r) {
			req.Token = d.Wizard.Token()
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

	// checkMetadata lets the wizard's metadata step catch a wrong key at once.
	checkMetadata := func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Token    string               `json:"token"`
			Metadata setup.MetadataChoice `json:"metadata"`
		}
		if !decodeJSON(w, r, &req) || !tokenOK(w, r, req.Token) || !checkMetadataChoice(w, r, d.Log, &req.Metadata) {
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}

	return []route{
		{"GET", "/api/v1/system/info", http.HandlerFunc(info)},
		{"POST", "/api/v1/setup/metadata/check", http.HandlerFunc(checkMetadata)},
		{"GET", "/api/v1/openapi.yaml", http.HandlerFunc(serveSpec)},
		{"POST", "/api/v1/setup/token", http.HandlerFunc(checkToken)},
		{"POST", "/api/v1/setup/database/test", http.HandlerFunc(testDB)},
		{"POST", "/api/v1/setup/complete", http.HandlerFunc(complete)},
	}
}

// checkMetadataChoice tidies the wizard's metadata answers, checks the
// language and country, and checks any own keys with their providers (as
// the settings do). It answers the request itself when something is wrong.
func checkMetadataChoice(w http.ResponseWriter, r *http.Request, log *slog.Logger, m *setup.MetadataChoice) bool {
	m.Language, m.Country = strings.TrimSpace(m.Language), strings.ToUpper(strings.TrimSpace(m.Country))
	m.TMDbKey, m.FanartKey, m.OMDbKey = strings.TrimSpace(m.TMDbKey), strings.TrimSpace(m.FanartKey), strings.TrimSpace(m.OMDbKey)
	st := metadata.Settings{Language: m.Language, Country: m.Country, TMDbKey: m.TMDbKey, FanartKey: m.FanartKey, OMDbKey: m.OMDbKey}
	if err := st.Validate(); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return false
	}
	return checkProviderKeys(r.Context(), w, log, st, m.TMDbKey != "", m.OMDbKey != "", m.FanartKey != "")
}

func retryAfter(d time.Duration) string {
	return strconv.Itoa(int(d.Seconds()) + 1)
}

// localCaller reports whether a request comes straight from this computer or
// the local network (loopback, private and link-local addresses), as when
// someone sets up a server they have just installed. Those callers need no
// setup token; anyone else, and every request that came through a proxy
// (which could be relaying the internet), must enter the token from the log.
//
// In a container, a network address proves nothing: Docker's port
// forwarding hands visitors from anywhere to Muncher from the bridge's
// private address, without a forwarding header. There, only loopback (a
// browser inside the container) skips the token.
func localCaller(r *http.Request) bool {
	return localCallerIn(r, inContainer())
}

func localCallerIn(r *http.Request, container bool) bool {
	for _, h := range []string{"Forwarded", "X-Forwarded-For", "X-Real-Ip"} {
		if r.Header.Get(h) != "" {
			return false
		}
	}
	// The TCP peer itself, never an address a header claims.
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil || !localHost(r.Host) {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	return !container && (ip.IsPrivate() || ip.IsLinkLocalUnicast())
}

// inContainer reports whether Muncher runs in a Docker or Podman container.
var inContainer = sync.OnceValue(func() bool {
	for _, f := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(f); err == nil {
			return true
		}
	}
	return os.Getenv("container") != ""
})

// localHost reports whether the address the browser used is a local one: an
// IP address, localhost, a plain computer name ("nas") or a local-network
// name (.local, .lan, .home.arpa, .internal). A web page on someone else's
// domain that points its name at this server (DNS rebinding) is not local.
func localHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	if host == "" {
		return false
	}
	if net.ParseIP(host) != nil || host == "localhost" || !strings.Contains(host, ".") {
		return true
	}
	for _, suffix := range []string{".localhost", ".local", ".lan", ".home.arpa", ".internal"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}
