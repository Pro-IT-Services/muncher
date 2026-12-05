package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"muncher/internal/db"
	"muncher/internal/domain"
)

var (
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrAccountDisabled    = errors.New("account is disabled")
	ErrUnauthenticated    = errors.New("not signed in")
)

// RateLimitedError is returned when sign-in is temporarily locked.
type RateLimitedError struct{ RetryAfter time.Duration }

func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("too many failed attempts, retry in %s", e.RetryAfter.Round(time.Second))
}

// SessionLifetime is how long a device session stays valid.
const SessionLifetime = 365 * 24 * time.Hour

// touchInterval throttles last-used updates to keep writes rare.
const touchInterval = 5 * time.Minute

// DeviceInfo describes the client signing in.
type DeviceInfo struct {
	ID            string `json:"id"` // chosen by the client; stable per installation
	Name          string `json:"name"`
	Client        string `json:"client"`
	ClientVersion string `json:"version"`
	Platform      string `json:"platform"`
}

func (d *DeviceInfo) sanitize() {
	clip := func(s string, n int) string {
		s = strings.TrimSpace(s)
		for utf8.RuneCountInString(s) > n {
			_, size := utf8.DecodeLastRuneInString(s)
			s = s[:len(s)-size]
		}
		return s
	}
	d.ID = clip(d.ID, 128)
	d.Name = clip(d.Name, 100)
	d.Client = clip(d.Client, 100)
	d.ClientVersion = clip(d.ClientVersion, 50)
	d.Platform = clip(d.Platform, 50)
	if d.Name == "" {
		d.Name = "Unknown device"
	}
	if d.Client == "" {
		d.Client = "Unknown client"
	}
}

// Principal is an authenticated caller.
type Principal struct {
	User  *domain.User
	Token *domain.Token
}

// Service signs users in and authenticates requests.
type Service struct {
	store   db.Store
	limiter *Limiter
	// appLimiter and appAccounts limit app-password sign-in (OPDS, KOReader
	// sync), apart from normal sign-in.
	appLimiter, appAccounts *Limiter
	log                     *slog.Logger
	now                     func() time.Time

	// Secrets encrypts two-factor secrets (nil: two-factor sign-in cannot be
	// set up).
	Secrets SecretBox

	// OnActivity, if set, is called with each activity entry after it is stored.
	OnActivity func(*domain.Activity)

	codesOnce sync.Once
	dc        *deviceCodes
}

func (s *Service) announce(a *domain.Activity) {
	if s.OnActivity != nil {
		s.OnActivity(a)
	}
}

// NewService returns an auth service backed by store.
func NewService(store db.Store, log *slog.Logger) *Service {
	s := &Service{store: store, limiter: NewLimiter(), log: log, now: db.Now}
	s.appLimiter, s.appAccounts = newAppLimiters()
	return s
}

// SecretBox encrypts and decrypts small secrets with the server's key.
type SecretBox interface {
	Encrypt(plain string) (string, error)
	Decrypt(value string) (string, error)
}

// Login verifies credentials and issues a session token for the device.
// Signing in again from the same device replaces its previous token. code is
// the second factor, for accounts that have one (ErrTOTPRequired without).
func (s *Service) Login(ctx context.Context, username, password, code string, dev DeviceInfo, ip string) (string, *Principal, error) {
	u, err := s.VerifyLogin(ctx, username, password, code, ip)
	if err != nil {
		return "", nil, err
	}
	return s.issue(ctx, u, dev, ip, "signed in", u.PasswordHash)
}

// VerifyLogin checks a username, password and (for accounts that have one)
// second factor as signing in does, with the same lockout, without signing
// in. Linking a single sign-on identity to an account uses it.
func (s *Service) VerifyLogin(ctx context.Context, username, password, code, ip string) (*domain.User, error) {
	acct := domain.NormalizeUsername(username)
	ok, wait, release := s.limiter.Begin(ip, acct)
	defer release()
	if !ok {
		return nil, &RateLimitedError{RetryAfter: wait}
	}

	u, err := s.store.Users().GetByUsername(ctx, acct)
	if errors.Is(err, db.ErrNotFound) {
		if _, err := VerifyPasswordCtx(ctx, password, dummyHash); errors.Is(err, ErrBusy) {
			return nil, err
		}
		s.limiter.Fail(ip, acct)
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, err
	}
	ok, err = checkPassword(ctx, password, u)
	if errors.Is(err, ErrBusy) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil, ErrBusy
	}
	if err != nil {
		s.log.Error("stored password hash unreadable", "user", u.ID, "err", err)
		return nil, ErrInvalidCredentials
	}
	if !ok {
		s.limiter.Fail(ip, acct)
		s.audit(ctx, u.ID, "warn", "auth.login_failed", "Failed sign-in for "+u.Username, ip)
		return nil, ErrInvalidCredentials
	}
	if u.Disabled {
		return nil, ErrAccountDisabled
	}
	switch err := s.CheckTOTP(ctx, u, code); {
	case errors.Is(err, ErrTOTPRequired):
		return nil, err // the password was right: not a failure
	case errors.Is(err, ErrTOTPInvalid):
		s.limiter.Fail(ip, acct)
		s.audit(ctx, u.ID, "warn", "auth.login_failed", "Wrong two-factor code for "+u.Username, ip)
		return nil, err
	case err != nil:
		return nil, err
	}
	s.limiter.Succeed(ip, acct)
	return u, nil
}

// checkPassword checks password against u's. An account without a password
// (made by single sign-on) never matches, after the same work as a check.
func checkPassword(ctx context.Context, password string, u *domain.User) (bool, error) {
	if !u.HasPassword() {
		_, err := VerifyPasswordCtx(ctx, password, dummyHash)
		return false, err
	}
	return VerifyPasswordCtx(ctx, password, u.PasswordHash)
}

// Issue creates a session token for a user's device (after a password
// check, or a device code the user approved). Signing in again from the same
// device replaces its previous token.
func (s *Service) Issue(ctx context.Context, u *domain.User, dev DeviceInfo, ip, how string) (string, *Principal, error) {
	return s.issue(ctx, u, dev, ip, how, "")
}

// IssueAfterPassword is Issue for a sign-in whose password VerifyLogin
// checked: if the password changed meanwhile, no token is issued.
func (s *Service) IssueAfterPassword(ctx context.Context, u *domain.User, dev DeviceInfo, ip, how string) (string, *Principal, error) {
	return s.issue(ctx, u, dev, ip, how, u.PasswordHash)
}

// issue is Issue bound to the password hash a sign-in was checked against:
// if the password changed (or the account was disabled) meanwhile, no token
// is issued, so a sign-in that raced a password change cannot outlive it.
func (s *Service) issue(ctx context.Context, u *domain.User, dev DeviceInfo, ip, how, verifiedHash string) (string, *Principal, error) {
	if u.Disabled {
		return "", nil, ErrAccountDisabled
	}
	dev.sanitize()
	if dev.ID == "" {
		dev.ID = db.NewID()
	}
	raw, hash := NewToken()
	now := s.now()
	exp := now.Add(SessionLifetime)
	tok := &domain.Token{
		ID: db.NewID(), UserID: u.ID, Kind: domain.TokenSession, Hash: hash,
		CreatedAt: now, ExpiresAt: &exp,
	}

	var entry *domain.Activity
	err := s.store.InTx(ctx, func(r db.Repos) error {
		if verifiedHash != "" {
			// First statement: it takes the user row's lock, so it serializes
			// with a password change or admin reset.
			ok, err := r.Users().SetLastLoginIfCredential(ctx, u.ID, now, verifiedHash)
			if err != nil {
				return err
			}
			if !ok {
				return ErrInvalidCredentials
			}
		}
		d, err := r.Devices().GetByClientID(ctx, u.ID, dev.ID)
		switch {
		case errors.Is(err, db.ErrNotFound):
			d = &domain.Device{
				ID: db.NewID(), UserID: u.ID, ClientDeviceID: dev.ID, CreatedAt: now,
			}
			fillDevice(d, dev, now, ip)
			if err := r.Devices().Insert(ctx, d); err != nil {
				return err
			}
		case err != nil:
			return err
		default:
			fillDevice(d, dev, now, ip)
			if err := r.Devices().UpdateSeen(ctx, d); err != nil {
				return err
			}
			if err := r.Tokens().RevokeForDevice(ctx, d.ID, now); err != nil {
				return err
			}
		}
		tok.DeviceID = d.ID
		if err := r.Tokens().Insert(ctx, tok); err != nil {
			return err
		}
		if err := r.Users().SetLastLogin(ctx, u.ID, now); err != nil {
			return err
		}
		u.LastLoginAt = &now
		entry = &domain.Activity{
			ID: db.NewID(), At: now, UserID: u.ID, Severity: "info", Kind: "auth.login",
			Message: fmt.Sprintf("%s %s on %s (%s)", u.Username, how, d.Name, d.Client),
			Data:    jsonObj("ip", ip, "device", d.ID),
		}
		return r.Activity().Add(ctx, entry)
	})
	if err != nil {
		return "", nil, err
	}
	s.announce(entry)
	return raw, &Principal{User: u, Token: tok}, nil
}

func fillDevice(d *domain.Device, dev DeviceInfo, now time.Time, ip string) {
	d.Name, d.Client, d.ClientVersion, d.Platform = dev.Name, dev.Client, dev.ClientVersion, dev.Platform
	d.LastSeenAt, d.LastIP = now, ip
}

// Authenticate resolves a raw token to a principal.
func (s *Service) Authenticate(ctx context.Context, raw string) (*Principal, error) {
	if !looksLikeToken(raw) {
		return nil, ErrUnauthenticated
	}
	tok, err := s.store.Tokens().GetByHash(ctx, HashToken(raw))
	if errors.Is(err, db.ErrNotFound) {
		return nil, ErrUnauthenticated
	}
	if err != nil {
		return nil, err
	}
	now := s.now()
	if !tok.Usable(now) {
		return nil, ErrUnauthenticated
	}
	u, err := s.store.Users().Get(ctx, tok.UserID)
	if errors.Is(err, db.ErrNotFound) {
		return nil, ErrUnauthenticated
	}
	if err != nil {
		return nil, err
	}
	if u.Disabled {
		return nil, ErrUnauthenticated
	}
	if tok.LastUsedAt == nil || now.Sub(*tok.LastUsedAt) > touchInterval {
		if err := s.store.Tokens().Touch(ctx, tok.ID, now); err != nil {
			s.log.Warn("could not update token last-used time", "err", err)
		}
	}
	return &Principal{User: u, Token: tok}, nil
}

// Logout revokes the caller's token.
func (s *Service) Logout(ctx context.Context, p *Principal) error {
	err := s.store.Tokens().Revoke(ctx, p.Token.ID, s.now())
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	return err
}

func (s *Service) audit(ctx context.Context, userID, severity, kind, msg, ip string) {
	a := &domain.Activity{
		ID: db.NewID(), At: s.now(), UserID: userID, Severity: severity, Kind: kind,
		Message: msg, Data: jsonObj("ip", ip),
	}
	if err := s.store.Activity().Add(ctx, a); err != nil {
		s.log.Warn("could not write activity log", "err", err)
		return
	}
	s.announce(a)
}
