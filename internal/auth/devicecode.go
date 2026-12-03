package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"sync"
	"time"
)

// Device-code sign-in (as in RFC 8628) for TVs and other devices without a
// keyboard: the device shows a short code, someone already signed in enters
// it at /link and approves, and the device's polling then gets its own token.

// Device-code errors, reported to the polling device.
var (
	ErrAuthorizationPending = errors.New("waiting for someone to approve the code")
	ErrSlowDown             = errors.New("polling too often")
	ErrExpiredCode          = errors.New("the code has expired; start again")
	ErrDeniedCode           = errors.New("the sign-in was declined")
	ErrUnknownCode          = errors.New("no such code; check it and try again")
	ErrTooManyCodes         = errors.New("too many sign-ins waiting; try again in a few minutes")
	ErrTooManyAttempts      = errors.New("too many wrong codes; try again later")
)

// Device-code timing.
const (
	DeviceCodeTTL = 10 * time.Minute
	PollInterval  = 5 * time.Second
	maxPending    = 200
	maxPerIP      = 10
	maxWrongCodes = 10
)

// Letters only, without vowels (no words) and without letters that look
// alike on a TV screen.
const codeAlphabet = "BCDFGHJKLMNPQRSTVWXZ"

type pendingCode struct {
	deviceHash string
	userCode   string
	dev        DeviceInfo
	ip         string
	expires    time.Time
	lastPoll   time.Time
	approvedBy string
	// approvedWith is the approving session's token: if it is revoked (a
	// password change, sign-out, removed device) before the device polls,
	// the approval no longer counts.
	approvedWith string
	denied       bool
}

type deviceCodes struct {
	mu       sync.Mutex
	byDevice map[string]*pendingCode
	byUser   map[string]*pendingCode
	wrong    map[string][]time.Time // user id → recent wrong codes
}

func (s *Service) codes() *deviceCodes {
	s.codesOnce.Do(func() {
		s.dc = &deviceCodes{byDevice: map[string]*pendingCode{}, byUser: map[string]*pendingCode{}, wrong: map[string][]time.Time{}}
	})
	return s.dc
}

// NormalizeUserCode turns what someone typed into the stored form.
func NormalizeUserCode(code string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(code) {
		if r >= 'A' && r <= 'Z' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// FormatUserCode shows a code as two groups: "BDFG-HJKL".
func FormatUserCode(code string) string {
	if len(code) == 8 {
		return code[:4] + "-" + code[4:]
	}
	return code
}

func newUserCode() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = codeAlphabet[int(b[i])%len(codeAlphabet)]
	}
	return string(b)
}

func (c *deviceCodes) prune(now time.Time) {
	for k, p := range c.byDevice {
		if now.After(p.expires) {
			delete(c.byDevice, k)
			delete(c.byUser, p.userCode)
		}
	}
}

// StartDeviceCode registers a device waiting to be approved. It returns the
// secret device code (for polling) and the short code to show.
func (s *Service) StartDeviceCode(dev DeviceInfo, ip string) (deviceCode, userCode string, err error) {
	dev.sanitize()
	c := s.codes()
	now := s.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.prune(now)
	if len(c.byDevice) >= maxPending {
		return "", "", ErrTooManyCodes
	}
	fromIP := 0
	for _, p := range c.byDevice {
		if p.ip == ip {
			fromIP++
		}
	}
	if fromIP >= maxPerIP {
		return "", "", ErrTooManyCodes
	}
	raw, hash := NewToken()
	code := newUserCode()
	for c.byUser[code] != nil {
		code = newUserCode()
	}
	p := &pendingCode{deviceHash: hash, userCode: code, dev: dev, ip: ip, expires: now.Add(DeviceCodeTTL)}
	c.byDevice[hash] = p
	c.byUser[code] = p
	return raw, code, nil
}

// LookupDeviceCode tells a signed-in user which device asks to sign in.
// Wrong codes count towards a limit per user.
func (s *Service) LookupDeviceCode(userID, userCode string) (DeviceInfo, error) {
	c := s.codes()
	now := s.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.prune(now)
	recent := c.wrong[userID][:0]
	for _, t := range c.wrong[userID] {
		if now.Sub(t) < 15*time.Minute {
			recent = append(recent, t)
		}
	}
	c.wrong[userID] = recent
	if len(recent) >= maxWrongCodes {
		return DeviceInfo{}, ErrTooManyAttempts
	}
	p := c.byUser[NormalizeUserCode(userCode)]
	if p == nil || p.denied || p.approvedBy != "" {
		c.wrong[userID] = append(c.wrong[userID], now)
		return DeviceInfo{}, ErrUnknownCode
	}
	return p.dev, nil
}

// DecideDeviceCode approves (or declines) a code for the signed-in user.
func (s *Service) DecideDeviceCode(ctx context.Context, by *Principal, userCode string, approve bool) (DeviceInfo, error) {
	u := by.User
	dev, err := s.LookupDeviceCode(u.ID, userCode)
	if err != nil {
		return dev, err
	}
	c := s.codes()
	c.mu.Lock()
	p := c.byUser[NormalizeUserCode(userCode)]
	if p != nil {
		if approve {
			p.approvedBy = u.ID
			if by.Token != nil {
				p.approvedWith = by.Token.ID
			}
		} else {
			p.denied = true
		}
	}
	c.mu.Unlock()
	if approve {
		s.audit(ctx, u.ID, "info", "auth.device_code", u.Username+" approved a sign-in for "+dev.Name, p.ip)
	}
	return dev, nil
}

// PollDeviceCode is called by the waiting device. Once approved it returns
// a token, exactly once.
func (s *Service) PollDeviceCode(ctx context.Context, deviceCode, ip string) (string, *Principal, error) {
	if !looksLikeToken(deviceCode) {
		return "", nil, ErrUnknownCode
	}
	hash := HashToken(deviceCode)
	c := s.codes()
	now := s.now()
	c.mu.Lock()
	p := c.byDevice[hash]
	if p == nil {
		c.mu.Unlock()
		return "", nil, ErrExpiredCode
	}
	if now.After(p.expires) {
		delete(c.byDevice, hash)
		delete(c.byUser, p.userCode)
		c.mu.Unlock()
		return "", nil, ErrExpiredCode
	}
	if !p.lastPoll.IsZero() && now.Sub(p.lastPoll) < PollInterval-time.Second {
		p.lastPoll = now
		c.mu.Unlock()
		return "", nil, ErrSlowDown
	}
	p.lastPoll = now
	switch {
	case p.denied:
		delete(c.byDevice, hash)
		delete(c.byUser, p.userCode)
		c.mu.Unlock()
		return "", nil, ErrDeniedCode
	case p.approvedBy == "":
		c.mu.Unlock()
		return "", nil, ErrAuthorizationPending
	}
	// One use only.
	delete(c.byDevice, hash)
	delete(c.byUser, p.userCode)
	userID, dev, with := p.approvedBy, p.dev, p.approvedWith
	c.mu.Unlock()

	// The approving session must still be valid.
	toks, err := s.store.Tokens().ListByUser(ctx, userID)
	if err != nil {
		return "", nil, err
	}
	live := false
	for _, t := range toks {
		if t.ID == with && t.Usable(now) {
			live = true
		}
	}
	if !live {
		return "", nil, ErrDeniedCode
	}

	u, err := s.store.Users().Get(ctx, userID)
	if err != nil {
		return "", nil, err
	}
	return s.Issue(ctx, u, dev, ip, "signed in with a code")
}
