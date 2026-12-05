package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// Two-factor sign-in with time-based one-time codes (RFC 6238: SHA-1,
// 30-second steps, 6 digits), which every authenticator app supports.

var (
	// ErrTOTPRequired: the password was right, and the account also needs
	// the code from its authenticator app.
	ErrTOTPRequired = errors.New("enter the 6-digit code from your authenticator app")
	// ErrTOTPInvalid: the code (or recovery code) is wrong or already used.
	ErrTOTPInvalid = errors.New("that code is not right, or was already used")
	// ErrTOTPNotSetUp: no setup is in progress to confirm.
	ErrTOTPNotSetUp = errors.New("start setting up two-factor sign-in first")
	// ErrNoSecretBox: the server cannot store secrets.
	ErrTOTPUnreadable = errors.New("this server cannot read your two-factor secret (its secret key changed, as after a restore " +
		"onto another computer): sign in with a recovery code, then set two-factor sign-in up again")
	ErrNoSecretBox = errors.New("two-factor sign-in needs the server's secret key")
)

const (
	totpPeriod    = 30
	totpDigits    = 6
	totpSkew      = 1 // steps accepted either side of now (clock drift)
	recoveryCount = 10
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// newTOTPSecret returns a fresh 160-bit secret in base32, as apps expect.
func newTOTPSecret() string {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b32.EncodeToString(b)
}

func totpAt(key []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	m := hmac.New(sha1.New, key)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, v%1_000_000)
}

// matchTOTP returns the time step a code belongs to, if it is valid now.
func matchTOTP(secret, code string, now time.Time) (int64, bool) {
	key, err := b32.DecodeString(strings.ToUpper(secret))
	if err != nil || len(code) != totpDigits {
		return 0, false
	}
	cur := now.Unix() / totpPeriod
	for d := -totpSkew; d <= totpSkew; d++ {
		step := cur + int64(d)
		if subtle.ConstantTimeCompare([]byte(totpAt(key, step)), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// TOTPCode is the code an authenticator app shows for secret at t (for
// tests and tools).
func TOTPCode(secret string, t time.Time) string {
	key, err := b32.DecodeString(strings.ToUpper(secret))
	if err != nil {
		return ""
	}
	return totpAt(key, t.Unix()/totpPeriod)
}

// TOTPURI is the otpauth:// address an authenticator app reads (QR code).
func TOTPURI(issuer, account, secret string) string {
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{"secret": {secret}, "issuer": {issuer}, "algorithm": {"SHA1"},
		"digits": {fmt.Sprint(totpDigits)}, "period": {fmt.Sprint(totpPeriod)}}
	return "otpauth://totp/" + label + "?" + q.Encode()
}

// normalizeCode drops spaces and dashes people type into codes.
func normalizeCode(c string) string {
	return strings.ToLower(strings.NewReplacer(" ", "", "-", "", "\t", "").Replace(strings.TrimSpace(c)))
}

func hashRecovery(code string) string {
	sum := sha256.Sum256([]byte("muncher-recovery:" + normalizeCode(code)))
	return hex.EncodeToString(sum[:])
}

func newRecoveryCodes() (plain []string, hashes string) {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	var hs []string
	for range recoveryCount {
		b := make([]byte, 10)
		if _, err := rand.Read(b); err != nil {
			panic(err)
		}
		for i := range b {
			b[i] = alphabet[int(b[i])%len(alphabet)]
		}
		c := string(b[:5]) + "-" + string(b[5:])
		plain = append(plain, c)
		hs = append(hs, hashRecovery(c))
	}
	j, _ := json.Marshal(hs)
	return plain, string(j)
}

// TOTPStatus is what a user (or an admin) sees of a two-factor setup.
type TOTPStatus struct {
	Enabled      bool `json:"enabled"`
	RecoveryLeft int  `json:"recoveryCodesLeft"`
	SetupStarted bool `json:"setupStarted"`
}

// TOTPStatus reports a user's two-factor setup.
func (s *Service) TOTPStatus(ctx context.Context, userID string) (TOTPStatus, error) {
	t, err := s.store.Users().GetTOTP(ctx, userID)
	if errors.Is(err, db.ErrNotFound) {
		return TOTPStatus{}, nil
	}
	if err != nil {
		return TOTPStatus{}, err
	}
	var hs []string
	_ = json.Unmarshal([]byte(t.Recovery), &hs)
	return TOTPStatus{Enabled: t.Enabled, RecoveryLeft: len(hs), SetupStarted: t.Pending != ""}, nil
}

// HasTOTP reports whether a user signs in with a second factor.
func (s *Service) HasTOTP(ctx context.Context, userID string) bool {
	t, err := s.store.Users().GetTOTP(ctx, userID)
	return err == nil && t.Enabled
}

// BeginTOTP starts (or restarts) a setup: a new secret kept aside until the
// user confirms a code from it. An existing setup keeps working meanwhile.
func (s *Service) BeginTOTP(ctx context.Context, u *domain.User, issuer string) (secret, uri string, err error) {
	if s.Secrets == nil {
		return "", "", ErrNoSecretBox
	}
	secret = newTOTPSecret()
	enc, err := s.Secrets.Encrypt(secret)
	if err != nil {
		return "", "", err
	}
	t, err := s.store.Users().GetTOTP(ctx, u.ID)
	if errors.Is(err, db.ErrNotFound) {
		t, err = &domain.TOTP{UserID: u.ID, Recovery: "[]"}, nil
	}
	if err != nil {
		return "", "", err
	}
	t.Pending, t.UpdatedAt = enc, s.now()
	if err := s.store.Users().SaveTOTP(ctx, t); err != nil {
		return "", "", err
	}
	return secret, TOTPURI(issuer, u.Username, secret), nil
}

// ConfirmTOTP finishes a setup with a code from the new secret and returns
// fresh recovery codes (shown once).
func (s *Service) ConfirmTOTP(ctx context.Context, u *domain.User, code string) ([]string, error) {
	if s.Secrets == nil {
		return nil, ErrNoSecretBox
	}
	t, err := s.store.Users().GetTOTP(ctx, u.ID)
	if errors.Is(err, db.ErrNotFound) || (err == nil && t.Pending == "") {
		return nil, ErrTOTPNotSetUp
	}
	if err != nil {
		return nil, err
	}
	secret, err := s.Secrets.Decrypt(t.Pending)
	if err != nil {
		return nil, err
	}
	step, ok := matchTOTP(secret, normalizeCode(code), s.now())
	if !ok {
		return nil, ErrTOTPInvalid
	}
	plain, hashes := newRecoveryCodes()
	t.Secret, t.Pending, t.Enabled, t.LastStep, t.Recovery, t.UpdatedAt = t.Pending, "", true, step, hashes, s.now()
	if err := s.store.Users().SaveTOTP(ctx, t); err != nil {
		return nil, err
	}
	s.audit(ctx, u.ID, "info", "auth.2fa_enabled", u.Username+" turned on two-factor sign-in", "")
	return plain, nil
}

// NewRecoveryCodes replaces a user's recovery codes.
func (s *Service) NewRecoveryCodes(ctx context.Context, u *domain.User) ([]string, error) {
	t, err := s.store.Users().GetTOTP(ctx, u.ID)
	if err != nil || !t.Enabled {
		return nil, ErrTOTPNotSetUp
	}
	plain, hashes := newRecoveryCodes()
	t.Recovery, t.UpdatedAt = hashes, s.now()
	if err := s.store.Users().SaveTOTP(ctx, t); err != nil {
		return nil, err
	}
	return plain, nil
}

// DisableTOTP removes a user's two-factor setup. by is who did it.
func (s *Service) DisableTOTP(ctx context.Context, u *domain.User, by *domain.User) error {
	if err := s.store.Users().DeleteTOTP(ctx, u.ID); err != nil {
		return err
	}
	msg := u.Username + " turned off two-factor sign-in"
	if by != nil && by.ID != u.ID {
		msg = by.Username + " turned off two-factor sign-in for " + u.Username
	}
	s.audit(ctx, u.ID, "warn", "auth.2fa_disabled", msg, "")
	return nil
}

// CheckTOTP checks a second factor for a user who has one: a current code
// (each usable once) or an unused recovery code (used up). A user without
// two-factor sign-in passes. An empty code gives ErrTOTPRequired.
func (s *Service) CheckTOTP(ctx context.Context, u *domain.User, code string) error {
	t, err := s.store.Users().GetTOTP(ctx, u.ID)
	if errors.Is(err, db.ErrNotFound) || (err == nil && !t.Enabled) {
		return nil
	}
	if err != nil {
		return err
	}
	code = normalizeCode(code)
	if code == "" {
		return ErrTOTPRequired
	}
	if len(code) == totpDigits {
		if s.Secrets == nil {
			return ErrNoSecretBox
		}
		secret, err := s.Secrets.Decrypt(t.Secret)
		if err != nil {
			return ErrTOTPUnreadable
		}
		step, ok := matchTOTP(secret, code, s.now())
		if !ok {
			return ErrTOTPInvalid
		}
		if used, err := s.store.Users().UseTOTPStep(ctx, u.ID, step); err != nil {
			return err
		} else if !used {
			return ErrTOTPInvalid // a code already used: no replay
		}
		return nil
	}
	var hs []string
	_ = json.Unmarshal([]byte(t.Recovery), &hs)
	want := hashRecovery(code)
	for i, h := range hs {
		if subtle.ConstantTimeCompare([]byte(h), []byte(want)) == 1 {
			rest := append(append([]string{}, hs[:i]...), hs[i+1:]...)
			j, _ := json.Marshal(rest)
			if ok, err := s.store.Users().UseTOTPRecovery(ctx, u.ID, t.Recovery, string(j)); err != nil {
				return err
			} else if !ok {
				return ErrTOTPInvalid
			}
			s.audit(ctx, u.ID, "warn", "auth.2fa_recovery", fmt.Sprintf("%s signed in with a recovery code (%d left)", u.Username, len(rest)), "")
			return nil
		}
	}
	return ErrTOTPInvalid
}

// CheckSecondFactor checks only the second factor of someone who proved
// who they are another way (a single sign-on provider that does not ask
// for one itself), with the sign-in lockout. Accounts without two-factor
// sign-in pass.
func (s *Service) CheckSecondFactor(ctx context.Context, u *domain.User, code, ip string) error {
	acct := domain.NormalizeUsername(u.Username)
	ok, wait, release := s.limiter.Begin(ip, acct)
	defer release()
	if !ok {
		return &RateLimitedError{RetryAfter: wait}
	}
	switch err := s.CheckTOTP(ctx, u, code); {
	case errors.Is(err, ErrTOTPInvalid):
		s.limiter.Fail(ip, acct)
		s.audit(ctx, u.ID, "warn", "auth.login_failed", "Wrong two-factor code for "+u.Username, ip)
		return err
	case err != nil:
		return err
	}
	s.limiter.Succeed(ip, acct)
	return nil
}

// Reauthenticate checks a signed-in person's password and, when they have
// one, their second factor, before a change to their two-factor sign-in.
// Wrong answers count against the same lockout as signing in, so a stolen
// session cannot be used to guess either.
func (s *Service) Reauthenticate(ctx context.Context, u *domain.User, password, code, ip string) error {
	acct := domain.NormalizeUsername(u.Username)
	ok, wait, release := s.limiter.Begin(ip, acct)
	defer release()
	if !ok {
		return &RateLimitedError{RetryAfter: wait}
	}
	ok, err := checkPassword(ctx, password, u)
	if errors.Is(err, ErrBusy) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return ErrBusy
	}
	if err != nil || !ok {
		s.limiter.Fail(ip, acct)
		return ErrInvalidCredentials
	}
	switch err := s.CheckTOTP(ctx, u, code); {
	case errors.Is(err, ErrTOTPInvalid):
		s.limiter.Fail(ip, acct)
		s.audit(ctx, u.ID, "warn", "auth.2fa_failed", "Wrong two-factor code for "+u.Username, ip)
		return err
	case err != nil:
		return err
	}
	return nil
}
