package api

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"time"

	"muncher/internal/auth"
	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/forwarded"
)

// Books for e-readers and reading apps: the OPDS catalogue (/opds/) and a
// KOReader sync server (/kosync/). Both live outside /api/v1, as their
// clients expect, and both sign in with app passwords only (HTTP Basic for
// OPDS, KOReader's user name and key for KOSync): a session token or the
// account password does not open them, and an app password opens nothing
// else. Their passwords travel with every request, so they are refused over
// plain HTTP unless the visitor is on the local network or an admin allowed
// it.

// keyBookApps holds the e-reader settings.
const keyBookApps = "books.apps"

// BookAppSettings are the admin's choices for OPDS and KOReader sync.
type BookAppSettings struct {
	// AllowHTTP lets e-readers use them over plain HTTP from anywhere, not
	// only from the local network. Off by default: app passwords would
	// cross the internet readable.
	AllowHTTP bool `json:"allowHttp"`
}

func (s *server) loadBookApps(ctx context.Context) BookAppSettings {
	var st BookAppSettings
	if raw, err := s.Store.Settings().Get(ctx, keyBookApps); err == nil {
		_ = json.Unmarshal([]byte(raw), &st)
	}
	return st
}

func (s *server) getBookAppSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.loadBookApps(r.Context()))
}

func (s *server) putBookAppSettings(w http.ResponseWriter, r *http.Request) {
	var st BookAppSettings
	if !decodeJSON(w, r, &st) {
		return
	}
	b, _ := json.Marshal(st)
	if err := s.Store.Settings().Set(r.Context(), keyBookApps, string(b)); err != nil {
		s.internalError(w, "save e-reader settings", err)
		return
	}
	p := principal(r)
	severity, msg := "info", "E-reader settings changed by "+p.User.Username
	if st.AllowHTTP {
		severity, msg = "warn", "OPDS and KOReader sync allowed over plain HTTP by "+p.User.Username
	}
	s.Activity.Add(r.Context(), p.User.ID, severity, "settings.books", msg, nil)
	writeJSON(w, http.StatusOK, st)
}

// ── transport ────────────────────────────────────────────────────────────

// bookTransportOK reports whether OPDS and KOReader sync may be used on this
// request: over HTTPS (directly, or as a trusted proxy says), from the home
// network, or anywhere once the admin allowed plain HTTP.
func (s *server) bookTransportOK(r *http.Request) bool {
	return forwarded.HTTPS(r) || homeNetwork(r, inContainer()) || s.loadBookApps(r.Context()).AllowHTTP
}

// homeNetwork is forwarded.Local (the connection, or a trusted proxy that
// named the visitor; never anyone else's headers), and in a container a
// little stricter: there Docker hands visitors from anywhere to Muncher from
// the bridge's private address, so without a trusted proxy only loopback
// counts.
func homeNetwork(r *http.Request, container bool) bool {
	if !forwarded.Local(r) {
		return false
	}
	if !container || forwarded.Trusted(r) {
		return true
	}
	ip := net.ParseIP(clientIP(r))
	return ip != nil && ip.IsLoopback()
}

// ── signing in with app passwords ────────────────────────────────────────

type bookUserKey struct{}

// bookUser is the person an OPDS or KOSync request signed in as.
func bookUser(r *http.Request) *domain.User {
	u, _ := r.Context().Value(bookUserKey{}).(*domain.User)
	return u
}

func withBookUser(r *http.Request, u *domain.User) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), bookUserKey{}, u))
}

func basicChallenge(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Basic realm="Muncher books", charset="UTF-8"`)
	plainError(w, http.StatusUnauthorized, "Sign in with your Muncher user name and an app password (Account, App passwords).")
}

func plainError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(msg + "\n"))
}

// twoFactorFirst refuses e-readers of someone who must turn on two-factor
// sign-in before anything else.
const twoFactorFirst = "Turn on two-factor sign-in in your Muncher account first."

const httpRefused = "This server accepts e-readers only over HTTPS, or over HTTP from its local network. " +
	"Use the https:// address, or ask the admin to allow plain HTTP."

// opdsAuthed admits an OPDS request signed in with HTTP Basic and an app
// password, over an accepted transport.
func (s *server) opdsAuthed(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.bookTransportOK(r) {
			plainError(w, http.StatusForbidden, httpRefused)
			return
		}
		name, password, ok := r.BasicAuth()
		if !ok {
			basicChallenge(w)
			return
		}
		u, err := s.Auth.CheckAppPassword(r.Context(), name, password, clientIP(r))
		var rl *auth.RateLimitedError
		switch {
		case err == nil:
		case errors.As(err, &rl):
			w.Header().Set("Retry-After", retryAfter(rl.RetryAfter))
			plainError(w, http.StatusTooManyRequests, rl.Error())
			return
		case errors.Is(err, auth.ErrInvalidCredentials), errors.Is(err, auth.ErrAccountDisabled):
			basicChallenge(w)
			return
		default:
			s.Log.Error("app password check failed", "err", err)
			plainError(w, http.StatusInternalServerError, "internal server error")
			return
		}
		// The same rule as Muncher's own API: two-factor sign-in first.
		if must, err := s.mustSetUpTwoFactor(r.Context(), u); err != nil {
			s.Log.Error("two-factor requirement", "err", err)
			plainError(w, http.StatusInternalServerError, "internal server error")
			return
		} else if must {
			plainError(w, http.StatusForbidden, twoFactorFirst)
			return
		}
		h(w, withBookUser(r, u))
	})
}

// ── app passwords in the web app ─────────────────────────────────────────

type appPasswordJSON struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Scope      string     `json:"scope"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
	LastIP     string     `json:"lastIp,omitempty"`
}

func toAppPasswordJSON(p *domain.AppPassword) appPasswordJSON {
	return appPasswordJSON{p.ID, p.Name, p.Scope, p.CreatedAt, p.LastUsedAt, p.LastIP}
}

func (s *server) writeAppPasswords(w http.ResponseWriter, r *http.Request, userID string) {
	list, err := s.Store.AppPasswords().ListByUser(r.Context(), userID)
	if err != nil {
		s.internalError(w, "list app passwords", err)
		return
	}
	out := make([]appPasswordJSON, len(list))
	for i, p := range list {
		out[i] = toAppPasswordJSON(p)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) listAppPasswords(w http.ResponseWriter, r *http.Request) {
	s.writeAppPasswords(w, r, principal(r).User.ID)
}

// createAppPassword makes an app password for the signed-in person. It
// needs a sign-in session (not an API key or a device's token) and the
// account password, with the second factor when there is one, so a stolen
// session or token cannot mint a lasting password of its own.
func (s *server) createAppPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string `json:"name"`
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	p := principal(r)
	if p.Token == nil || p.Token.Kind != domain.TokenSession {
		writeError(w, http.StatusForbidden, "forbidden", "app passwords are made in the web app, signed in with your password")
		return
	}
	if !s.reauthenticate(w, r, req.Password, req.Code) {
		return
	}
	raw, ap, err := s.Auth.CreateAppPassword(r.Context(), p.User, req.Name, clientIP(r))
	switch {
	case errors.Is(err, auth.ErrAppPasswordName), errors.Is(err, auth.ErrTooManyAppPasswords):
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	case err != nil:
		s.internalError(w, "create app password", err)
		return
	}
	// The password is in this answer only; it is not kept.
	writeJSON(w, http.StatusCreated, map[string]any{"appPassword": toAppPasswordJSON(ap), "password": raw})
}

func (s *server) revokeAppPassword(w http.ResponseWriter, r *http.Request) {
	me := principal(r).User
	s.revokeAppPasswordOf(w, r, me, me, r.PathValue("id"))
}

// userAppPasswords lists another person's app passwords (admins, by the
// rules for managing accounts).
func (s *server) userAppPasswords(w http.ResponseWriter, r *http.Request) {
	u, ok := s.managedUser(w, r)
	if !ok {
		return
	}
	s.writeAppPasswords(w, r, u.ID)
}

func (s *server) revokeUserAppPassword(w http.ResponseWriter, r *http.Request) {
	u, ok := s.managedUser(w, r)
	if !ok {
		return
	}
	s.revokeAppPasswordOf(w, r, u, principal(r).User, r.PathValue("appPassword"))
}

func (s *server) revokeAppPasswordOf(w http.ResponseWriter, r *http.Request, u, by *domain.User, id string) {
	err := s.Auth.RevokeAppPassword(r.Context(), u, by, id, clientIP(r))
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such app password")
	case err != nil:
		s.internalError(w, "revoke app password", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
