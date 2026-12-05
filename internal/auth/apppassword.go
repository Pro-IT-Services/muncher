package auth

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
	"unicode/utf8"

	"muncher/internal/db"
	"muncher/internal/domain"
)

// App passwords are for e-readers and apps that cannot sign in the usual
// way: OPDS catalogues sign in with HTTP Basic, and KOReader sync sends the
// MD5 of a password with every request. Each is made by the server (120
// random bits), shown once, and opens only the OPDS catalogue and KOReader
// sync: the session-token check (Authenticate) and the account password
// check (Login) never look at them, so they cannot reach /api/v1, the
// Jellyfin-compatible API or the web app.
//
// Only two hashes are kept: the SHA-256 of the password, and the SHA-256 of
// its hex MD5. KOReader's key (the MD5) is, by that protocol's design, as
// good as the password for KOReader sync; storing only a hash of it means a
// copy of the database cannot be replayed. The passwords are random, so a
// fast hash is enough (as for session tokens).

// MaxAppPasswords is how many app passwords one person may have.
const MaxAppPasswords = 50

// appPasswordAlphabet has 32 letters and digits that are easy to tell apart
// on an e-reader's keyboard (no l, o, 0 or 1).
const appPasswordAlphabet = "abcdefghijkmnpqrstuvwxyz23456789"

// appPasswordLen is the number of characters (24 × 5 bits = 120 bits), shown
// in groups of four: "abcd-efgh-…".
const appPasswordLen = 24

var (
	// ErrTooManyAppPasswords: the person has MaxAppPasswords already.
	ErrTooManyAppPasswords = fmt.Errorf("you can have at most %d app passwords; revoke one first", MaxAppPasswords)
	// ErrAppPasswordName: the name is empty or too long.
	ErrAppPasswordName = errors.New("give the app password a name of up to 100 characters")
)

// NewAppPassword returns a new random app password in its usual form.
func NewAppPassword() string {
	b := make([]byte, appPasswordLen)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	raw := make([]byte, appPasswordLen)
	for i, c := range b {
		raw[i] = appPasswordAlphabet[c&31] // 256 is a multiple of 32: no bias
	}
	return group(string(raw))
}

func group(s string) string {
	var out strings.Builder
	for i := 0; i < len(s); i += 4 {
		if i > 0 {
			out.WriteByte('-')
		}
		out.WriteString(s[i:min(len(s), i+4)])
	}
	return out.String()
}

// normalizeAppPassword accepts an app password typed with other case,
// without its dashes or with spaces, and returns its usual form.
func normalizeAppPassword(p string) string {
	if len(p) > 64 {
		return ""
	}
	var b strings.Builder
	for _, c := range strings.ToLower(p) {
		if c == '-' || c == ' ' {
			continue
		}
		b.WriteRune(c)
	}
	s := b.String()
	if len(s) != appPasswordLen {
		return ""
	}
	return group(s)
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// KOSyncKey is what KOReader sends as its key for a password: the hex MD5.
func KOSyncKey(password string) string {
	sum := md5.Sum([]byte(password))
	return hex.EncodeToString(sum[:])
}

// appPasswordHashes are the stored forms of an app password.
func appPasswordHashes(password string) (hash, kosync string) {
	return sha256Hex(password), sha256Hex(KOSyncKey(password))
}

// CreateAppPassword makes a new app password for u and returns it in clear
// (shown once) with its record. The activity log notes it.
func (s *Service) CreateAppPassword(ctx context.Context, u *domain.User, name, ip string) (string, *domain.AppPassword, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 100 {
		return "", nil, ErrAppPasswordName
	}
	raw := NewAppPassword()
	hash, kosync := appPasswordHashes(raw)
	now := s.now()
	p := &domain.AppPassword{ID: db.NewID(), UserID: u.ID, Name: name, Scope: domain.AppPasswordScopeBooks,
		Hash: hash, KOSyncHash: kosync, CreatedAt: now}
	var entry *domain.Activity
	err := s.store.InTx(ctx, func(r db.Repos) error {
		n, err := r.AppPasswords().CountByUser(ctx, u.ID)
		if err != nil {
			return err
		}
		if n >= MaxAppPasswords {
			return ErrTooManyAppPasswords
		}
		if err := r.AppPasswords().Insert(ctx, p); err != nil {
			return err
		}
		entry = &domain.Activity{ID: db.NewID(), At: now, UserID: u.ID, Severity: "info", Kind: "auth.app_password_created",
			Message: fmt.Sprintf("%s made the app password %q", u.Username, name), Data: jsonObj("ip", ip, "appPassword", p.ID)}
		return r.Activity().Add(ctx, entry)
	})
	if err != nil {
		return "", nil, err
	}
	s.announce(entry)
	return raw, p, nil
}

// RevokeAppPassword removes one of u's app passwords (db.ErrNotFound if u
// has no such password), by u or by an admin. The activity log notes it.
func (s *Service) RevokeAppPassword(ctx context.Context, u, by *domain.User, id, ip string) error {
	var entry *domain.Activity
	err := s.store.InTx(ctx, func(r db.Repos) error {
		list, err := r.AppPasswords().ListByUser(ctx, u.ID)
		if err != nil {
			return err
		}
		name := ""
		for _, p := range list {
			if p.ID == id {
				name = p.Name
			}
		}
		if err := r.AppPasswords().Delete(ctx, id, u.ID); err != nil {
			return err
		}
		msg := fmt.Sprintf("%s revoked the app password %q", u.Username, name)
		if by.ID != u.ID {
			msg = fmt.Sprintf("%s revoked %s's app password %q", by.Username, u.Username, name)
		}
		entry = &domain.Activity{ID: db.NewID(), At: s.now(), UserID: by.ID, Severity: "info", Kind: "auth.app_password_revoked",
			Message: msg, Data: jsonObj("ip", ip, "appPassword", id, "user", u.ID)}
		return r.Activity().Add(ctx, entry)
	})
	if err != nil {
		return err
	}
	s.announce(entry)
	return nil
}

// CheckAppPassword signs a person in with an app password (HTTP Basic, for
// OPDS). It returns ErrInvalidCredentials, ErrAccountDisabled or a
// *RateLimitedError; see checkApp for the limits.
func (s *Service) CheckAppPassword(ctx context.Context, username, password, ip string) (*domain.User, error) {
	norm := normalizeAppPassword(password)
	want := ""
	if norm != "" {
		want = sha256Hex(norm)
	}
	return s.checkApp(ctx, username, ip, "OPDS", func(p *domain.AppPassword) bool {
		return want != "" && EqualSecret(p.Hash, want)
	})
}

// CheckKOSyncKey signs a person in with KOReader's key: the hex MD5 of one of
// their app passwords, typed exactly as shown. Limits as CheckAppPassword.
func (s *Service) CheckKOSyncKey(ctx context.Context, username, key, ip string) (*domain.User, error) {
	key = strings.ToLower(strings.TrimSpace(key))
	want := ""
	if len(key) == 32 {
		want = sha256Hex(key)
	}
	return s.checkApp(ctx, username, ip, "KOReader sync", func(p *domain.AppPassword) bool {
		return want != "" && EqualSecret(p.KOSyncHash, want)
	})
}

// checkApp checks an app password before any limit: a right one always
// passes, so neither readers that load many covers at once, nor several
// behind one address, nor someone failing on purpose from many addresses
// can lock a person's e-readers out. The limits count failures only (per
// address, an IPv6 /64 counting as one, per address and account, and per
// account from anywhere) and refuse further wrong guesses for a while. App
// passwords have 120 random bits, so guessing is hopeless; the limits keep
// it, and the activity log it fills, small.
func (s *Service) checkApp(ctx context.Context, username, ip, what string, match func(*domain.AppPassword) bool) (*domain.User, error) {
	acct := domain.NormalizeUsername(username)
	u, err := s.store.Users().GetByUsername(ctx, acct)
	var list []*domain.AppPassword
	switch {
	case errors.Is(err, db.ErrNotFound):
		// The same reads as for a real account, so the time taken does not
		// tell whether the name exists.
		u = nil
		_, err = s.store.AppPasswords().ListByUser(ctx, db.NewID())
	case err == nil:
		list, err = s.store.AppPasswords().ListByUser(ctx, u.ID)
	}
	if err != nil {
		return nil, err
	}
	var found *domain.AppPassword
	for _, p := range list {
		// Every one is compared, so the time taken does not tell which.
		if match(p) && found == nil {
			found = p
		}
	}
	addr := limitAddr(ip)
	if found != nil {
		if u.Disabled {
			return nil, ErrAccountDisabled
		}
		s.appLimiter.Succeed(addr, acct)
		now := s.now()
		if found.LastUsedAt == nil || now.Sub(*found.LastUsedAt) > touchInterval || found.LastIP != ip {
			if err := s.store.AppPasswords().Touch(ctx, found.ID, now, ip); err != nil {
				s.log.Warn("could not update app password last-used time", "err", err)
			}
		}
		return u, nil
	}
	// A wrong guess: refused while a limit is reached, counted otherwise.
	if ok, wait := s.appLimiter.Allow(addr, acct); !ok {
		return nil, &RateLimitedError{RetryAfter: wait}
	}
	if ok, wait := s.appAccounts.Allow("", acct); !ok {
		return nil, &RateLimitedError{RetryAfter: wait}
	}
	s.appLimiter.Fail(addr, acct)
	s.appAccounts.Fail("", acct)
	if u != nil {
		// Written after the answer, so its time does not tell either.
		userID, msg := u.ID, "Wrong app password for "+u.Username+" ("+what+")"
		bg := context.WithoutCancel(ctx)
		go func() {
			c, cancel := context.WithTimeout(bg, 30*time.Second)
			defer cancel()
			s.audit(c, userID, "warn", "auth.app_password_failed", msg, ip)
		}()
	}
	return nil, ErrInvalidCredentials
}

// limitAddr is the address failures are counted against: an IPv6 address's
// /64 (one household or server usually has a whole one), an IPv4 address
// as it is.
func limitAddr(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	if a = a.Unmap(); a.Is6() {
		p, _ := a.Prefix(64)
		return p.String()
	}
	return a.String()
}

// newAppLimiters are the app-password limits on failures: those of sign-in
// per address and per account and address, and 50 per account from anywhere
// within 15 minutes, after which wrong app passwords for that account are
// refused for 15 minutes (right ones still pass, and normal sign-in is not
// affected).
func newAppLimiters() (*Limiter, *Limiter) {
	perAccount := NewLimiter()
	perAccount.PerAccountIP = 50
	perAccount.PerIP = 1 << 30 // keyed with no address: the account limit decides
	return NewLimiter(), perAccount
}
