package api

import (
	"errors"
	"net/http"

	"muncher/internal/auth"
	"muncher/internal/domain"
)

// Two-factor sign-in (TOTP): each person sets it up in their account, with an
// authenticator app. Administrators must have it before they may use the
// admin pages while the AdminTwoFactor feature is on (the default).

// twoFactorIssuer names the server in authenticator apps.
const twoFactorIssuer = "Muncher"

// needsTwoFactor reports whether u must set up two-factor sign-in before
// using the admin pages. Without the server's secret key two-factor sign-in
// cannot work, so it is not demanded then.
func (s *server) needsTwoFactor(r *http.Request, u *domain.User) bool {
	if !u.Role.IsAdmin() || s.Auth == nil || s.Auth.Secrets == nil {
		return false
	}
	if !s.loadFeatures(r.Context()).AdminTwoFactor {
		return false
	}
	return !s.Auth.HasTOTP(r.Context(), u.ID)
}

func twoFactorRequired(w http.ResponseWriter) {
	writeError(w, http.StatusForbidden, "2fa_required",
		"turn on two-factor sign-in in your account before using the admin pages")
}

type twoFactorJSON struct {
	auth.TOTPStatus
	// Required: the server demands it of this account (an administrator).
	Required bool `json:"required"`
	// Available: the server can offer it (it has its secret key).
	Available bool `json:"available"`
}

func (s *server) myTwoFactor(w http.ResponseWriter, r *http.Request) {
	u := principal(r).User
	st, err := s.Auth.TOTPStatus(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, "2fa status", err)
		return
	}
	writeJSON(w, http.StatusOK, twoFactorJSON{TOTPStatus: st,
		Required:  u.Role.IsAdmin() && s.loadFeatures(r.Context()).AdminTwoFactor,
		Available: s.Auth.Secrets != nil})
}

// setupTwoFactor starts a setup: the secret, and the otpauth:// address an
// authenticator app takes (as a QR code or typed in).
func (s *server) setupTwoFactor(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"` // needed when two-factor sign-in is already on
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	p := principal(r)
	// Replacing a working setup needs the second factor too, as turning it
	// off does (accounts without one need only the password).
	if !s.reauthenticate(w, r, req.Password, req.Code) {
		return
	}
	secret, uri, err := s.Auth.BeginTOTP(r.Context(), p.User, twoFactorIssuer)
	if s.twoFactorError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"secret": secret, "uri": uri})
}

func (s *server) enableTwoFactor(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	codes, err := s.Auth.ConfirmTOTP(r.Context(), principal(r).User, req.Code)
	if s.twoFactorError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recoveryCodes": codes})
}

func (s *server) disableTwoFactor(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	p := principal(r)
	if !s.reauthenticate(w, r, req.Password, req.Code) {
		return
	}
	if err := s.Auth.DisableTOTP(r.Context(), p.User, p.User); err != nil {
		s.internalError(w, "turn off 2fa", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) newRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	p := principal(r)
	if !s.reauthenticate(w, r, req.Password, req.Code) {
		return
	}
	codes, err := s.Auth.NewRecoveryCodes(r.Context(), p.User)
	if s.twoFactorError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recoveryCodes": codes})
}

// resetTwoFactor turns off another person's two-factor sign-in (a lost
// phone). Admins may do it for users, the owner for admins too.
func (s *server) resetTwoFactor(w http.ResponseWriter, r *http.Request) {
	u, ok := s.managedUser(w, r)
	if !ok {
		return
	}
	me := principal(r).User
	if u.ID == me.ID {
		writeError(w, http.StatusForbidden, "forbidden", "turn off your own two-factor sign-in in your account")
		return
	}
	if err := s.Auth.DisableTOTP(r.Context(), u, me); err != nil {
		s.internalError(w, "reset 2fa", err)
		return
	}
	if !s.unlinkAfterReset(w, r, u, me, "two-factor sign-in was reset") {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// reauthenticate checks the signed-in person's password and second factor
// (with the sign-in lockout), answering when they fail.
// An account without a password (made by single sign-on) confirms at its
// provider instead, shortly before; the second factor is still asked for.
func (s *server) reauthenticate(w http.ResponseWriter, r *http.Request, password, code string) bool {
	u := principal(r).User
	var err error
	if !u.HasPassword() && password == "" {
		if !s.ssoConfirmed(r) {
			reauthRequired(w)
			return false
		}
		err = s.Auth.CheckSecondFactor(r.Context(), u, code, clientIP(r))
	} else {
		err = s.Auth.Reauthenticate(r.Context(), u, password, code, clientIP(r))
	}
	var rl *auth.RateLimitedError
	switch {
	case err == nil:
		return true
	case errors.As(err, &rl):
		w.Header().Set("Retry-After", retryAfter(rl.RetryAfter))
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many attempts; try again later")
	case errors.Is(err, auth.ErrBusy):
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, "busy", "the server is busy; try again in a moment")
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, http.StatusUnprocessableEntity, "wrong_password", "the password is wrong")
	default:
		s.twoFactorError(w, err)
	}
	return false
}

// twoFactorError answers for err and reports whether there was one.
func (s *server) twoFactorError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, auth.ErrTOTPRequired):
		writeError(w, http.StatusUnprocessableEntity, "totp_required", err.Error())
	case errors.Is(err, auth.ErrTOTPInvalid):
		writeError(w, http.StatusUnprocessableEntity, "totp_invalid", err.Error())
	case errors.Is(err, auth.ErrTOTPUnreadable):
		writeError(w, http.StatusUnprocessableEntity, "totp_unreadable", err.Error())
	case errors.Is(err, auth.ErrTOTPNotSetUp):
		writeError(w, http.StatusConflict, "totp_not_set_up", err.Error())
	case errors.Is(err, auth.ErrNoSecretBox):
		writeError(w, http.StatusServiceUnavailable, "unavailable", err.Error())
	default:
		s.internalError(w, "two-factor sign-in", err)
	}
	return true
}
