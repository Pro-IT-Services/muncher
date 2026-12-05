// Package ssotest is a stand-in OpenID Connect provider for tests: discovery,
// a key set, an authorization step driven by the test, and a token endpoint
// that checks the code, the redirect address, PKCE and the client secret,
// and signs ID tokens with a test key (or, on request, wrongly).
package ssotest

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// Provider is a running stand-in provider.
type Provider struct {
	*httptest.Server
	Issuer       string
	ClientID     string
	ClientSecret string

	rsaKey *rsa.PrivateKey
	ecKey  *ecdsa.PrivateKey

	mu    sync.Mutex
	codes map[string]*grant
	// Alg signs the next ID tokens: RS256 (the default), ES256, or the
	// forgeries "none" and "HS256" (keyed with the RSA public key).
	Alg string
	// KeyID overrides the key id in the token header (a key not published).
	KeyID string
	// Tamper changes an ID token's claims before signing.
	Tamper func(claims map[string]any)
	// SendIss adds the RFC 9207 iss parameter to the redirect back.
	SendIss bool
	// JWKSHits counts key set downloads.
	JWKSHits int

	extraKeys []map[string]any // published after RotateKey
}

type grant struct {
	challenge, redirect, nonce string
	claims                     map[string]any
}

// New starts a provider; it stops with the test.
func New(t testing.TB) *Provider {
	t.Helper()
	rk, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ek, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p := &Provider{ClientID: "muncher-test", ClientSecret: "s3cret-" + rand.Text(), rsaKey: rk, ecKey: ek,
		codes: map[string]*grant{}, Alg: "RS256"}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", p.discovery)
	mux.HandleFunc("GET /jwks", p.jwks)
	mux.HandleFunc("POST /token", p.token)
	p.Server = httptest.NewServer(mux)
	p.Issuer = p.URL
	t.Cleanup(p.Close)
	return p
}

func (p *Provider) discovery(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"issuer":                                p.Issuer,
		"authorization_endpoint":                p.URL + "/authorize",
		"token_endpoint":                        p.URL + "/token",
		"jwks_uri":                              p.URL + "/jwks",
		"response_types_supported":              []string{"code"},
		"id_token_signing_alg_values_supported": []string{"RS256", "ES256"},
		"code_challenge_methods_supported":      []string{"S256"},
	})
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (p *Provider) jwks(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	p.JWKSHits++
	keys := []map[string]any{
		{"kty": "RSA", "kid": "rsa1", "use": "sig", "alg": "RS256",
			"n": b64(p.rsaKey.N.Bytes()), "e": b64(big.NewInt(int64(p.rsaKey.E)).Bytes())},
		{"kty": "EC", "kid": "ec1", "use": "sig", "alg": "ES256", "crv": "P-256",
			"x": b64(pad32(p.ecKey.X.Bytes())), "y": b64(pad32(p.ecKey.Y.Bytes()))},
	}
	keys = append(keys, p.extraKeys...)
	p.mu.Unlock()
	writeJSON(w, map[string]any{"keys": keys})
}

func pad32(b []byte) []byte {
	out := make([]byte, 32)
	copy(out[32-len(b):], b)
	return out
}

// Authorize plays the provider's sign-in page: it reads the address the
// server sent the browser to, checks it, and returns the address the
// provider sends the browser back to, for someone with these claims (sub
// at least).
func (p *Provider) Authorize(t testing.TB, authURL string, claims map[string]any) string {
	t.Helper()
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if !strings.HasPrefix(authURL, p.URL+"/authorize?") || q.Get("response_type") != "code" ||
		q.Get("client_id") != p.ClientID || q.Get("code_challenge_method") != "S256" ||
		q.Get("code_challenge") == "" || q.Get("state") == "" || q.Get("nonce") == "" ||
		!strings.Contains(" "+q.Get("scope")+" ", " openid ") {
		t.Fatalf("bad authorization request: %s", authURL)
	}
	code := rand.Text()
	p.mu.Lock()
	p.codes[code] = &grant{challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri"), nonce: q.Get("nonce"), claims: claims}
	p.mu.Unlock()
	back := url.Values{"code": {code}, "state": {q.Get("state")}}
	if p.SendIss {
		back.Set("iss", p.Issuer)
	}
	return q.Get("redirect_uri") + "?" + back.Encode()
}

func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", 400)
		return
	}
	fail := func(code string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
	}
	id, secret, ok := r.BasicAuth()
	if ok {
		id, _ = url.QueryUnescape(id)
		secret, _ = url.QueryUnescape(secret)
	} else {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	if id != p.ClientID || secret != p.ClientSecret {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(401)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_client"})
		return
	}
	if r.PostForm.Get("grant_type") != "authorization_code" {
		fail("unsupported_grant_type")
		return
	}
	p.mu.Lock()
	g := p.codes[r.PostForm.Get("code")]
	delete(p.codes, r.PostForm.Get("code")) // one use
	p.mu.Unlock()
	if g == nil {
		fail("invalid_grant")
		return
	}
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if b64(sum[:]) != g.challenge || r.PostForm.Get("redirect_uri") != g.redirect {
		fail("invalid_grant")
		return
	}
	now := time.Now()
	claims := map[string]any{"iss": p.Issuer, "aud": p.ClientID, "exp": now.Add(5 * time.Minute).Unix(),
		"iat": now.Unix(), "nonce": g.nonce}
	for k, v := range g.claims {
		claims[k] = v
	}
	p.mu.Lock()
	tamper := p.Tamper
	p.mu.Unlock()
	if tamper != nil {
		tamper(claims)
	}
	writeJSON(w, map[string]any{"access_token": "at-" + rand.Text(), "token_type": "Bearer", "expires_in": 300,
		"id_token": p.Sign(claims)})
}

// Sign makes an ID token with the provider's current algorithm and key.
func (p *Provider) Sign(claims map[string]any) string {
	p.mu.Lock()
	alg, kid := p.Alg, p.KeyID
	p.mu.Unlock()
	if kid == "" {
		kid = map[string]string{"RS256": "rsa1", "ES256": "ec1", "HS256": "rsa1"}[alg]
	}
	head := map[string]any{"alg": alg, "typ": "JWT"}
	if kid != "" {
		head["kid"] = kid
	}
	hb, _ := json.Marshal(head)
	cb, _ := json.Marshal(claims)
	input := b64(hb) + "." + b64(cb)
	sum := sha256.Sum256([]byte(input))
	var sig []byte
	switch alg {
	case "RS256":
		sig, _ = rsa.SignPKCS1v15(nil, p.rsaKey, crypto.SHA256, sum[:])
	case "ES256":
		r, s, _ := ecdsa.Sign(rand.Reader, p.ecKey, sum[:])
		sig = append(pad32(r.Bytes()), pad32(s.Bytes())...)
	case "HS256":
		// The classic forgery: an HMAC keyed with the public key.
		der, _ := x509.MarshalPKIXPublicKey(&p.rsaKey.PublicKey)
		m := hmac.New(sha256.New, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
		m.Write([]byte(input))
		sig = m.Sum(nil)
	case "none":
	default:
		panic(fmt.Sprintf("ssotest: unknown alg %q", alg))
	}
	return input + "." + b64(sig)
}

// RotateKey makes a new RSA key the signing key; the key set publishes it
// with a new key id, as providers do when they rotate.
func (p *Provider) RotateKey(t testing.TB) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rsaKey = k
	p.KeyID = "rsa2"
	p.extraKeys = []map[string]any{{"kty": "RSA", "kid": "rsa2", "use": "sig", "alg": "RS256",
		"n": b64(k.N.Bytes()), "e": b64(big.NewInt(int64(k.E)).Bytes())}}
}

// Set changes the provider's behaviour under its lock.
func (p *Provider) Set(fn func(p *Provider)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fn(p)
}

// Hits returns how often the key set was downloaded.
func (p *Provider) Hits() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.JWKSHits
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
