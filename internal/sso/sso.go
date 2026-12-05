// Package sso signs people in with OpenID Connect providers an admin added
// (Keycloak, Authentik, Authelia, Google and the like): the authorization
// code flow with PKCE, state and nonce, and a careful check of the ID token.
//
// An account is found by the provider's issuer and subject, never by e-mail.
// Someone new is either linked to an existing account, after they prove they
// own it with its password (and second factor), or gets a new account when
// the admin allows it. Everything in flight (sign-ins started, and choices
// waiting after the provider answered) is kept in memory for ten minutes; a
// restart only means starting again.
package sso

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"

	"muncher/internal/auth"
	"muncher/internal/domain"
)

// FlowTTL is how long a sign-in may take at the provider, and how long a
// choice waits after it.
const FlowTTL = 10 * time.Minute

const (
	maxWaiting      = 2000 // flows (or choices) waiting in all
	maxWaitingPerIP = 20
)

// ErrTooMany: too many sign-ins are waiting.
var ErrTooMany = errors.New("too many sign-ins waiting; try again in a few minutes")

// SecretBox encrypts and decrypts the client secrets.
type SecretBox interface {
	Encrypt(plain string) (string, error)
	Decrypt(value string) (string, error)
}

// Service holds what single sign-on keeps between requests.
type Service struct {
	Box SecretBox
	Log *slog.Logger
	// Client calls the providers (NewClient when nil).
	Client *http.Client
	// Now is the clock (time.Now when nil).
	Now func() time.Time

	// Flows are sign-ins sent to a provider, by state.
	Flows Waiting[Flow]
	// Choices wait for the person to link an account, make one, or give
	// their second factor, after the provider answered.
	Choices Waiting[Choice]
	// Reauths are sessions just confirmed at a provider (accounts without a
	// password).
	Reauths Grants

	mu        sync.Mutex
	verifiers map[string]cachedVerifier
	once      sync.Once
	cl        *http.Client
}

func (s *Service) client() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	s.once.Do(func() { s.cl = NewClient() })
	return s.cl
}

// HTTPClient is the client used to reach providers.
func (s *Service) HTTPClient() *http.Client { return s.client() }

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Forget drops the cached keys of a provider (changed or deleted).
func (s *Service) Forget(providerID string) {
	s.mu.Lock()
	delete(s.verifiers, providerID)
	s.mu.Unlock()
}

// Flow is a sign-in sent to a provider.
type Flow struct {
	ProviderID  string
	RedirectURI string // exactly as sent to the provider
	Nonce       string
	Verifier    string // PKCE
	Return      string // where to go afterwards: a path on this server
	Device      auth.DeviceInfo
	// LinkUserID and LinkTokenID: someone signed in (with the session
	// LinkTokenID) links the provider to their account, or, with Reauth,
	// confirms at the provider that it is still them.
	LinkUserID  string
	LinkTokenID string
	Reauth      bool
}

// Choice is what waits after the provider answered.
type Choice struct {
	ProviderID string
	Issuer     string
	Subject    string
	Label      string // who they are at the provider
	Name       string
	Username   string // suggested for a new account
	Groups     []string
	Return     string
	Device     auth.DeviceInfo
	// UserID is set when the account is known and only its second factor
	// is missing.
	UserID   string
	Attempts int
}

// NewSecret returns 32 random bytes, URL-safe: states, nonces, PKCE
// verifiers and cookie values.
func NewSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// Waiting keeps values for FlowTTL under a random secret; only a hash of
// the secret is kept. A value can be taken once.
type Waiting[T any] struct {
	mu sync.Mutex
	m  map[string]*waiting[T]
}

type waiting[T any] struct {
	v       T
	ip      string
	expires time.Time
}

func hashKey(secret string) string {
	s := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(s[:])
}

// Put stores v and returns its secret. When an address has many waiting,
// its oldest is dropped (someone who keeps clicking still gets in); only a
// full store refuses.
func (w *Waiting[T]) Put(v T, ip string, now time.Time) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.m == nil {
		w.m = map[string]*waiting[T]{}
	}
	perIP, oldest := 0, ""
	for k, e := range w.m {
		if now.After(e.expires) {
			delete(w.m, k)
		} else if e.ip == ip {
			perIP++
			if oldest == "" || e.expires.Before(w.m[oldest].expires) {
				oldest = k
			}
		}
	}
	if perIP >= maxWaitingPerIP {
		delete(w.m, oldest)
	}
	if len(w.m) >= maxWaiting {
		return "", ErrTooMany
	}
	secret := NewSecret()
	w.m[hashKey(secret)] = &waiting[T]{v: v, ip: ip, expires: now.Add(FlowTTL)}
	return secret, nil
}

// Take removes and returns the value under secret, if it has not expired.
func (w *Waiting[T]) Take(secret string, now time.Time) (T, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var zero T
	if secret == "" || w.m == nil {
		return zero, false
	}
	k := hashKey(secret)
	e, ok := w.m[k]
	if !ok {
		return zero, false
	}
	delete(w.m, k)
	if now.After(e.expires) {
		return zero, false
	}
	return e.v, true
}

// Peek returns the value under secret without taking it.
func (w *Waiting[T]) Peek(secret string, now time.Time) (T, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var zero T
	if secret == "" || w.m == nil {
		return zero, false
	}
	e, ok := w.m[hashKey(secret)]
	if !ok || now.After(e.expires) {
		return zero, false
	}
	return e.v, true
}

// Update changes the value under secret, keeping its expiry.
func (w *Waiting[T]) Update(secret string, v T) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if e, ok := w.m[hashKey(secret)]; ok {
		e.v = v
	}
}

// ReturnPath accepts only a path on this server to go back to after signing
// in: it starts with one "/", names no other host or scheme (not even with
// backslashes or control characters, which browsers read loosely), and is
// not an API address. Encoded dots, slashes and backslashes are refused
// too: no page of the app needs them, and they hide path tricks. Anything
// else becomes "/".
func ReturnPath(p string) string {
	if p == "" || len(p) > 2048 || !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") {
		return "/"
	}
	lower := strings.ToLower(p)
	if strings.Contains(lower, "%2e") || strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") {
		return "/"
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f || r == '\\' {
			return "/"
		}
	}
	u, err := url.Parse(p)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" ||
		!strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") || strings.HasPrefix(u.Path, "/api/") {
		return "/"
	}
	u.Fragment, u.RawFragment = "", ""
	out := u.RequestURI()
	if !strings.HasPrefix(out, "/") || strings.HasPrefix(out, "//") {
		return "/"
	}
	return out
}

// WithParam adds a query parameter to a return path.
func WithParam(path, key, value string) string {
	u, err := url.Parse(ReturnPath(path))
	if err != nil {
		return "/"
	}
	q := u.Query()
	q.Set(key, value)
	u.RawQuery = q.Encode()
	return ReturnPath(u.RequestURI())
}

// SuggestUsername makes a username from what the provider says (never
// used to find an account, only offered for a new one).
func SuggestUsername(c *Claims) string {
	for _, s := range []string{c.PreferredUsername, strings.SplitN(c.Email, "@", 2)[0], c.Name} {
		var b strings.Builder
		for _, r := range strings.TrimSpace(s) {
			if r == ' ' {
				r = '.'
			}
			b.WriteRune(r)
		}
		if name := b.String(); ValidUsername(name) {
			return name
		}
	}
	return ""
}

// ValidUsername checks a username chosen for an account single sign-on
// makes: stricter than usual, plain ASCII letters, digits, '.', '_' and
// '-', so no name can pass for another one in a different script.
func ValidUsername(name string) bool {
	if domain.ValidateUsername(name) != nil {
		return false
	}
	for _, r := range name {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-'
		if !ok {
			return false
		}
	}
	return true
}

// CleanText takes control and invisible formatting characters (among them
// the bidirectional overrides that make text read differently from what it
// is) out of a name a provider sent, for showing.
func CleanText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
}

// ReauthFor is how long a confirmation at the provider counts, and how
// recent the provider's sign-in must be for it.
const ReauthFor = 5 * time.Minute

// Grants are sessions whose person confirmed at their provider, a moment
// ago, that it is them: an account without a password may then change its
// sign-in settings for ReauthFor.
type Grants struct {
	mu sync.Mutex
	m  map[string]grant // by session token ID
}

type grant struct {
	userID  string
	expires time.Time
}

// Grant records a confirmation for a session.
func (g *Grants) Grant(tokenID, userID string, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.m == nil {
		g.m = map[string]grant{}
	}
	for k, e := range g.m {
		if now.After(e.expires) {
			delete(g.m, k)
		}
	}
	if len(g.m) >= maxWaiting {
		return
	}
	g.m[tokenID] = grant{userID, now.Add(ReauthFor)}
}

// Until reports until when a session's confirmation counts (zero: it does
// not).
func (g *Grants) Until(tokenID, userID string, now time.Time) time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	e, ok := g.m[tokenID]
	if !ok || e.userID != userID || now.After(e.expires) {
		return time.Time{}
	}
	return e.expires
}
