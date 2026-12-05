package sso

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Outgoing requests go only to addresses an admin entered (the issuer) or
// that the issuer's discovery document named when the admin saved the
// provider. They use HTTPS (plain HTTP only to this computer, for testing
// and for a provider running beside Muncher), give up after a timeout, read
// at most maxBody bytes, and never follow a redirect to another host.

const (
	requestTimeout = 10 * time.Second
	maxBody        = 512 << 10
	maxRedirects   = 3
)

// ErrTooLarge: an answer was larger than any discovery document, key set or
// token response needs to be.
var ErrTooLarge = errors.New("the provider's answer is too large")

// CheckURL accepts an address the server may call: https, or http to a
// loopback host; no user name or password in it, and no fragment.
func CheckURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Opaque != "" {
		return nil, fmt.Errorf("%q is not a web address", raw)
	}
	if u.User != nil || u.Fragment != "" {
		return nil, fmt.Errorf("%q must not contain a user name, password or #fragment", raw)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !Loopback(u.Hostname()) {
			return nil, fmt.Errorf("%q must use https (plain http only to this computer)", raw)
		}
	default:
		return nil, fmt.Errorf("%q must use https", raw)
	}
	return u, nil
}

// Loopback reports whether host names this computer.
func Loopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// limitedBody fails a read past the limit instead of silently truncating.
type limitedBody struct {
	rc   io.ReadCloser
	left int64
}

func (b *limitedBody) Read(p []byte) (int, error) {
	if b.left <= 0 {
		// One more byte would be over the limit: is there one?
		var one [1]byte
		if n, _ := b.rc.Read(one[:]); n > 0 {
			return 0, ErrTooLarge
		}
		return 0, io.EOF
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.rc.Read(p)
	b.left -= int64(n)
	return n, err
}

func (b *limitedBody) Close() error { return b.rc.Close() }

// guard checks every request (redirects too) and limits every answer.
type guard struct{ base http.RoundTripper }

func (g guard) RoundTrip(r *http.Request) (*http.Response, error) {
	if _, err := CheckURL(r.URL.String()); err != nil {
		return nil, err
	}
	resp, err := g.base.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	if resp.ContentLength > maxBody {
		resp.Body.Close()
		return nil, ErrTooLarge
	}
	resp.Body = &limitedBody{rc: resp.Body, left: maxBody}
	return resp, nil
}

// NewClient returns the HTTP client for talking to providers.
func NewClient() *http.Client {
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.ResponseHeaderTimeout = requestTimeout
	return &http.Client{
		Timeout:   requestTimeout,
		Transport: guard{base: base},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errors.New("too many redirects")
			}
			first := via[0].URL
			if !strings.EqualFold(req.URL.Host, first.Host) || (first.Scheme == "https" && req.URL.Scheme != "https") {
				return errors.New("the provider redirected to another address")
			}
			return nil
		},
	}
}

// Endpoints are what discovery found for an issuer.
type Endpoints struct {
	AuthURL    string
	TokenURL   string
	JWKSURL    string
	Algorithms []string // the signing algorithms both sides accept
}

// SupportedAlgorithms are the ID token signatures Muncher accepts: never
// "none", and never a shared-secret (HS*) signature, which a provider's
// public key could otherwise be abused to forge.
var SupportedAlgorithms = []string{"RS256", "ES256", "EdDSA"}

// DiscoveryError is a failed discovery: Msg is for the admin, Err (with
// details from the network or the answer) for the log.
type DiscoveryError struct {
	Msg string
	Err error
}

func (e *DiscoveryError) Error() string { return e.Msg }
func (e *DiscoveryError) Unwrap() error { return e.Err }

// Discover reads an issuer's discovery document and checks it: it must name
// the issuer exactly as entered, and endpoints Muncher may call.
func Discover(ctx context.Context, client *http.Client, issuer string) (Endpoints, error) {
	if _, err := CheckURL(issuer); err != nil {
		return Endpoints{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(issuer, "/")+"/.well-known/openid-configuration", nil)
	if err != nil {
		return Endpoints{}, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return Endpoints{}, &DiscoveryError{Msg: "could not reach the provider", Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Endpoints{}, fmt.Errorf("the provider's discovery document answered HTTP %d", resp.StatusCode)
	}
	var doc struct {
		Issuer        string   `json:"issuer"`
		Authorization string   `json:"authorization_endpoint"`
		Token         string   `json:"token_endpoint"`
		JWKS          string   `json:"jwks_uri"`
		ResponseTypes []string `json:"response_types_supported"`
		Algorithms    []string `json:"id_token_signing_alg_values_supported"`
		PKCE          []string `json:"code_challenge_methods_supported"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		// What the parser says repeats bits of the answer: for the log only.
		return Endpoints{}, &DiscoveryError{Msg: "the provider's discovery document is not readable", Err: err}
	}
	if doc.Issuer != issuer {
		return Endpoints{}, fmt.Errorf("the provider calls itself %q, not %q: enter its issuer exactly", clip(CleanText(doc.Issuer), 200), issuer)
	}
	for _, e := range []string{doc.Authorization, doc.Token, doc.JWKS} {
		if e == "" {
			return Endpoints{}, errors.New("the provider's discovery document lacks an endpoint")
		}
		if _, err := CheckURL(e); err != nil {
			return Endpoints{}, err
		}
	}
	if len(doc.ResponseTypes) > 0 && !slices.Contains(doc.ResponseTypes, "code") {
		return Endpoints{}, errors.New("the provider does not offer the authorization code flow")
	}
	if len(doc.PKCE) > 0 && !slices.Contains(doc.PKCE, "S256") {
		return Endpoints{}, errors.New("the provider does not offer PKCE with S256")
	}
	algs := SupportedAlgorithms
	if len(doc.Algorithms) > 0 {
		algs = nil
		for _, a := range SupportedAlgorithms {
			if slices.Contains(doc.Algorithms, a) {
				algs = append(algs, a)
			}
		}
		if len(algs) == 0 {
			return Endpoints{}, fmt.Errorf("the provider signs with %s; Muncher accepts %s",
				strings.Join(doc.Algorithms, ", "), strings.Join(SupportedAlgorithms, ", "))
		}
	}
	return Endpoints{AuthURL: doc.Authorization, TokenURL: doc.Token, JWKSURL: doc.JWKS, Algorithms: algs}, nil
}
