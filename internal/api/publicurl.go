package api

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// The server's public address: where people reach it from outside, as
// https://media.example.com. Addresses the server hands out for use
// elsewhere (single sign-on's redirect address, links sent to people) are
// built from it, never from the request, whose Host anyone can set.

// keyPublicURL is the setting that holds it, as {"url": "..."}.
const keyPublicURL = "public_url"

// normalizePublicURL checks an address the server is reached at:
// http or https, a host, nothing else (Muncher is served from the root).
func normalizePublicURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Opaque != "" {
		return "", errors.New("the public address must look like https://media.example.com")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", errors.New("the public address is only the scheme and host, as https://media.example.com")
	}
	return originOf(u.Scheme, u.Host), nil
}

// originOf is scheme://host, lowercased and without the scheme's default port.
func originOf(scheme, host string) string {
	scheme, host = strings.ToLower(scheme), strings.ToLower(host)
	if h, port, err := net.SplitHostPort(host); err == nil &&
		((scheme == "https" && port == "443") || (scheme == "http" && port == "80")) {
		host = h
		if strings.Contains(h, ":") {
			host = "[" + h + "]"
		}
	}
	return scheme + "://" + host
}

// publicURL is the server's public address, as scheme://host without a
// trailing slash, or "" when the admin has not set one. Everything that
// builds an address for use outside the request reads it here.
func (s *server) publicURL(ctx context.Context) string {
	raw, err := s.Store.Settings().Get(ctx, keyPublicURL)
	if err != nil {
		return ""
	}
	var v struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal([]byte(raw), &v)
	return v.URL
}

type publicURLJSON struct {
	PublicURL   string `json:"publicUrl"`
	RedirectURI string `json:"redirectUri"` // single sign-on's, to register at providers
}

func (s *server) getPublicURL(w http.ResponseWriter, r *http.Request) {
	pub := s.publicURL(r.Context())
	writeJSON(w, http.StatusOK, publicURLJSON{pub, redirectURIOf(pub)})
}

func (s *server) putPublicURL(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PublicURL string `json:"publicUrl"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	pub, err := normalizePublicURL(req.PublicURL)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	b, _ := json.Marshal(map[string]string{"url": pub})
	if err := s.Store.Settings().Set(r.Context(), keyPublicURL, string(b)); err != nil {
		s.internalError(w, "save public address", err)
		return
	}
	p := principal(r)
	s.Activity.Add(r.Context(), p.User.ID, "info", "settings.public_url", "Public address set to "+orNone(pub)+" by "+p.User.Username, nil)
	writeJSON(w, http.StatusOK, publicURLJSON{pub, redirectURIOf(pub)})
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}
