package sso

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"muncher/internal/domain"
)

// clockSkew is how far the provider's clock may be off from ours.
const clockSkew = time.Minute

// Claims is what Muncher takes from a verified ID token.
type Claims struct {
	Issuer            string
	Subject           string
	Name              string
	PreferredUsername string
	Email             string // shown, never used to find an account
	Groups            []string
	AuthTime          time.Time // when the person last signed in at the provider (zero: not said)
	AMR               []string  // how they did (RFC 8176)
	ACR               string    // the assurance level the provider names
}

// FreshSignIn reports whether the provider says the person signed in there
// within ReauthFor (it must say when: no auth_time is not fresh).
func (c *Claims) FreshSignIn(now time.Time) bool {
	return !c.AuthTime.IsZero() && !c.AuthTime.Before(now.Add(-ReauthFor)) && !c.AuthTime.After(now.Add(clockSkew))
}

// strongMethods are the RFC 8176 sign-in methods that show a second factor
// (or a factor that is two in one, such as a security key with a PIN).
var strongMethods = []string{"mfa", "otp", "hwk", "swk", "sc", "fpt", "face", "iris", "retina"}

// ProvesMFA reports whether the token shows the person signed in with a
// second factor: one of strongMethods among its methods, or an assurance
// level the admin named (acrValues, space-separated).
func (c *Claims) ProvesMFA(acrValues string) bool {
	for _, m := range c.AMR {
		if slices.Contains(strongMethods, m) {
			return true
		}
	}
	return c.ACR != "" && slices.Contains(strings.Fields(acrValues), c.ACR)
}

// Label is who the person is at the provider, for showing.
func (c *Claims) Label() string {
	for _, s := range []string{c.PreferredUsername, c.Email, c.Name} {
		if s != "" {
			return clip(s, 200)
		}
	}
	return clip(c.Subject, 200)
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

// Token errors, for the activity log (never with the token itself).
var (
	ErrTokenExchange = errors.New("the provider did not exchange the code")
	ErrNoIDToken     = errors.New("the provider's answer has no ID token")
	ErrIDToken       = errors.New("the ID token is not valid")
)

func algorithms(p *domain.OIDCProvider) []string {
	var stored []string
	_ = json.Unmarshal([]byte(p.Algorithms), &stored)
	var out []string
	for _, a := range stored {
		if slices.Contains(SupportedAlgorithms, a) {
			out = append(out, a)
		}
	}
	if len(out) == 0 {
		return []string{"RS256"} // what every provider must support
	}
	return out
}

// oauthConfig is the OAuth 2 client for a provider.
func (s *Service) oauthConfig(p *domain.OIDCProvider, redirectURI string) (*oauth2.Config, error) {
	secret := ""
	if p.SecretEnc != "" {
		if s.Box == nil {
			return nil, errors.New("the server cannot read stored secrets")
		}
		var err error
		if secret, err = s.Box.Decrypt(p.SecretEnc); err != nil {
			return nil, fmt.Errorf("the client secret cannot be read (enter it again): %w", err)
		}
	}
	return &oauth2.Config{
		ClientID: p.ClientID, ClientSecret: secret, RedirectURL: redirectURI, Scopes: strings.Fields(p.Scopes),
		Endpoint: oauth2.Endpoint{AuthURL: p.AuthURL, TokenURL: p.TokenURL, AuthStyle: oauth2.AuthStyleAutoDetect},
	}, nil
}

// AuthURL is where the browser goes to sign in at the provider: the
// authorization code flow with PKCE (S256), state and nonce. fresh asks the
// provider to have the person sign in again even if it remembers them
// (prompt=login, max_age=0): someone else's session left open at the
// provider must not link or confirm anything.
func (s *Service) AuthURL(p *domain.OIDCProvider, redirectURI, state, nonce, verifier string, fresh bool) (string, error) {
	conf, err := s.oauthConfig(p, redirectURI)
	if err != nil {
		return "", err
	}
	opts := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier), oidc.Nonce(nonce)}
	if fresh {
		opts = append(opts, oauth2.SetAuthURLParam("prompt", "login"), oauth2.SetAuthURLParam("max_age", "0"))
	}
	return conf.AuthCodeURL(state, opts...), nil
}

// Exchange trades an authorization code for an ID token at the provider's
// token endpoint (with the PKCE verifier and the client secret) and checks
// the token.
func (s *Service) Exchange(ctx context.Context, p *domain.OIDCProvider, redirectURI, code, verifier, nonce string) (*Claims, error) {
	conf, err := s.oauthConfig(p, redirectURI)
	if err != nil {
		return nil, err
	}
	ctx = oidc.ClientContext(ctx, s.client())
	tok, err := conf.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) {
			// The provider's own error code only: its answer is not repeated.
			return nil, fmt.Errorf("%w (%d %s)", ErrTokenExchange, re.Response.StatusCode, clip(re.ErrorCode, 64))
		}
		return nil, fmt.Errorf("%w: %s", ErrTokenExchange, redact(err.Error(), code))
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return nil, ErrNoIDToken
	}
	return s.VerifyIDToken(ctx, p, raw, nonce)
}

// redact keeps a value out of an error message.
func redact(msg, secret string) string {
	if secret == "" {
		return msg
	}
	return strings.ReplaceAll(msg, secret, "…")
}

// VerifyIDToken checks an ID token: its signature with the provider's keys
// and an accepted algorithm, the issuer, the audience (and the authorized
// party when there are several audiences), the expiry and issue times, and
// the nonce this sign-in sent.
func (s *Service) VerifyIDToken(ctx context.Context, p *domain.OIDCProvider, raw, nonce string) (*Claims, error) {
	if nonce == "" {
		return nil, fmt.Errorf("%w: no nonce to check", ErrIDToken)
	}
	tok, err := s.verifier(p).Verify(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrIDToken, err)
	}
	var c struct {
		Azp               string   `json:"azp"`
		Nbf               *float64 `json:"nbf"`
		Name              string   `json:"name"`
		PreferredUsername string   `json:"preferred_username"`
		Email             string   `json:"email"`
		AuthTime          *float64 `json:"auth_time"`
		AMR               []string `json:"amr"`
		ACR               string   `json:"acr"`
	}
	if err := tok.Claims(&c); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrIDToken, err)
	}
	now := s.now()
	switch {
	case tok.Subject == "" || len(tok.Subject) > 255:
		return nil, fmt.Errorf("%w: no usable subject", ErrIDToken)
	case tok.Expiry.IsZero() || now.After(tok.Expiry.Add(clockSkew)):
		return nil, fmt.Errorf("%w: expired", ErrIDToken)
	case tok.IssuedAt.IsZero() || tok.IssuedAt.After(now.Add(clockSkew)):
		return nil, fmt.Errorf("%w: issued in the future, or no issue time", ErrIDToken)
	case c.Nbf != nil && time.Unix(int64(*c.Nbf), 0).After(now.Add(clockSkew)):
		return nil, fmt.Errorf("%w: not valid yet", ErrIDToken)
	case subtle.ConstantTimeCompare([]byte(tok.Nonce), []byte(nonce)) != 1:
		return nil, fmt.Errorf("%w: the nonce does not match this sign-in", ErrIDToken)
	case len(tok.Audience) > 1 && c.Azp == "":
		return nil, fmt.Errorf("%w: several audiences and no authorized party", ErrIDToken)
	case c.Azp != "" && c.Azp != p.ClientID:
		return nil, fmt.Errorf("%w: issued to another client", ErrIDToken)
	}
	var all map[string]json.RawMessage
	if err := tok.Claims(&all); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrIDToken, err)
	}
	out := &Claims{
		Issuer: tok.Issuer, Subject: tok.Subject, Name: clip(CleanText(c.Name), 200),
		PreferredUsername: clip(CleanText(c.PreferredUsername), 200), Email: clip(CleanText(c.Email), 200),
		Groups: Groups(all[ParseMapping(p.Mapping).Claim]), ACR: clip(c.ACR, 200),
	}
	if c.AuthTime != nil && *c.AuthTime > 0 {
		out.AuthTime = time.Unix(int64(*c.AuthTime), 0)
	}
	for _, m := range c.AMR {
		if len(out.AMR) < 16 {
			out.AMR = append(out.AMR, clip(m, 32))
		}
	}
	return out, nil
}

// verifier returns the ID token checker for a provider, with its cached
// key set. The keys are fetched from the provider's key set address when
// first needed, and again when a token is signed with a key not in the
// cache (the provider rotated its keys).
func (s *Service) verifier(p *domain.OIDCProvider) *oidc.IDTokenVerifier {
	key := p.ID + "|" + p.UpdatedAt.String() + "|" + p.Issuer + "|" + p.JWKSURL + "|" + p.ClientID + "|" + p.Algorithms
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.verifiers[p.ID]; ok && v.key == key {
		return v.v
	}
	keys := oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), s.client()), p.JWKSURL)
	v := oidc.NewVerifier(p.Issuer, keys, &oidc.Config{
		ClientID: p.ClientID, SupportedSigningAlgs: algorithms(p),
		// Checked above, with a small allowance for clock skew.
		SkipExpiryCheck: true,
	})
	if s.verifiers == nil {
		s.verifiers = map[string]cachedVerifier{}
	}
	s.verifiers[p.ID] = cachedVerifier{key: key, v: v}
	return v
}

type cachedVerifier struct {
	key string
	v   *oidc.IDTokenVerifier
}
