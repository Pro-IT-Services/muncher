package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"muncher/internal/auth"
	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/forwarded"
	"muncher/internal/sso"
)

// Single sign-on with OpenID Connect providers. The browser is sent to the
// provider from this server's public address, and comes back to exactly
// <public address>/api/v1/auth/oidc/callback, the redirect address the
// admin registers at the provider. State, nonce and the PKCE verifier stay
// on the server; the browser holds only the state, in a short-lived cookie,
// so a callback that this browser did not start is refused.

const (
	oidcCallbackPath = "/api/v1/auth/oidc/callback"
	oidcCookiePath   = "/api/v1/auth/oidc/"
	// oidcFlowCookie holds the state of a sign-in sent to a provider. It is
	// SameSite=Lax: the provider sends the browser back with a top-level
	// navigation from its own site.
	oidcFlowCookie = "muncher_oidc"
	// oidcChoiceCookie names what waits after the provider answered (link
	// an account, make one, or the second factor).
	oidcChoiceCookie = "muncher_oidc_choice"

	maxChoiceAttempts = 5
)

// ── the public address (see publicurl.go) ────────────────────────────────

func redirectURIOf(public string) string {
	if public == "" {
		return ""
	}
	return public + oidcCallbackPath
}

// oidcRedirectURI is the redirect address for a sign-in started by r. The
// browser must be at the public address: the flow cookie it gets now has
// to come back with the provider's answer, which goes there.
func (s *server) oidcRedirectURI(w http.ResponseWriter, r *http.Request) (string, bool) {
	pub := s.publicURL(r.Context())
	if pub == "" {
		writeError(w, http.StatusServiceUnavailable, "sso_unavailable", "single sign-on needs the server's public address (Server → Sign-in)")
		return "", false
	}
	if originOf(forwarded.Scheme(r), r.Host) != pub {
		writeError(w, http.StatusConflict, "wrong_address", "single sign-on works at "+pub+"; open Muncher there")
		return "", false
	}
	return redirectURIOf(pub), true
}

// ── admin: providers ─────────────────────────────────────────────────────

type oidcProviderJSON struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Issuer      string      `json:"issuer"`
	ClientID    string      `json:"clientId"`
	HasSecret   bool        `json:"hasSecret"` // the secret itself is never shown
	Scopes      string      `json:"scopes"`
	AuthURL     string      `json:"authUrl"`
	TokenURL    string      `json:"tokenUrl"`
	JWKSURL     string      `json:"jwksUrl"`
	Algorithms  []string    `json:"algorithms"`
	Enabled     bool        `json:"enabled"`
	AllowCreate bool        `json:"allowCreate"`
	AllowAdmin  bool        `json:"allowAdmin"`
	Enforces2FA bool        `json:"enforces2fa"`
	MFAACR      string      `json:"mfaAcr"`
	Mapping     sso.Mapping `json:"mapping"`
	// OwnerOnly: the provider may make admins or skip the second factor,
	// so only the owner may change it.
	OwnerOnly bool `json:"ownerOnly"`
}

func toProviderJSON(p *domain.OIDCProvider) oidcProviderJSON {
	var algs []string
	_ = json.Unmarshal([]byte(p.Algorithms), &algs)
	if algs == nil {
		algs = []string{}
	}
	return oidcProviderJSON{ID: p.ID, Name: p.Name, Issuer: p.Issuer, ClientID: p.ClientID, HasSecret: p.SecretEnc != "",
		Scopes: p.Scopes, AuthURL: p.AuthURL, TokenURL: p.TokenURL, JWKSURL: p.JWKSURL, Algorithms: algs,
		Enabled: p.Enabled, AllowCreate: p.AllowCreate, AllowAdmin: p.AllowAdmin, Enforces2FA: p.Enforces2FA, MFAACR: p.MFAACR,
		Mapping: sso.ParseMapping(p.Mapping), OwnerOnly: ownerOnly(p)}
}

// ownerOnly reports whether a provider holds settings only the owner may
// make: groups that make admins, or trusting the provider's second factor.
func ownerOnly(p *domain.OIDCProvider) bool {
	return p.AllowAdmin || p.Enforces2FA || p.MFAACR != "" || sso.ParseMapping(p.Mapping).GivesAdmin()
}

func (s *server) listOIDCProviders(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.OIDC().ListProviders(r.Context())
	if err != nil {
		s.internalError(w, "list sign-in providers", err)
		return
	}
	out := make([]oidcProviderJSON, len(list))
	for i, p := range list {
		out[i] = toProviderJSON(p)
	}
	pub := s.publicURL(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"providers": out, "publicUrl": pub, "redirectUri": redirectURIOf(pub),
		"algorithms": sso.SupportedAlgorithms})
}

// oidcProviderInput is what an admin sends. Absent fields keep their value.
type oidcProviderInput struct {
	Name         *string      `json:"name"`
	Issuer       *string      `json:"issuer"`
	ClientID     *string      `json:"clientId"`
	ClientSecret *string      `json:"clientSecret"` // empty or absent: keep the stored one
	ClearSecret  bool         `json:"clearSecret"`  // a public client, without a secret
	Scopes       *string      `json:"scopes"`
	Enabled      *bool        `json:"enabled"`
	AllowCreate  *bool        `json:"allowCreate"`
	AllowAdmin   *bool        `json:"allowAdmin"`
	Enforces2FA  *bool        `json:"enforces2fa"`
	MFAACR       *string      `json:"mfaAcr"` // assurance levels that show a second factor
	Mapping      *sso.Mapping `json:"mapping"`
	// Rediscover reads the issuer's discovery document again (the provider
	// moved its endpoints or keys).
	Rediscover bool `json:"rediscover"`
}

func validText(s string, max int) bool {
	if s == "" || utf8.RuneCountInString(s) > max {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// validScopes checks a space-separated scope list that includes "openid".
func validScopes(s string) bool {
	f := strings.Fields(s)
	if len(f) == 0 || len(f) > 20 || len(s) > 500 || !slices.Contains(f, "openid") {
		return false
	}
	for _, sc := range f {
		for _, r := range sc {
			if r <= 0x20 || r >= 0x7f || r == '"' || r == '\\' {
				return false
			}
		}
	}
	return true
}

func (s *server) saveOIDCProvider(create bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in oidcProviderInput
		if !decodeJSON(w, r, &in) {
			return
		}
		ctx := r.Context()
		me := principal(r).User
		isOwner := me.Role == domain.RoleOwner
		now := db.Now()
		p := &domain.OIDCProvider{ID: db.NewID(), Scopes: "openid profile email", Enabled: true, CreatedAt: now,
			Mapping: mustJSON(sso.DefaultMapping()), Algorithms: "[]"}
		if !create {
			var err error
			if p, err = s.Store.OIDC().GetProvider(ctx, r.PathValue("id")); errors.Is(err, db.ErrNotFound) {
				writeError(w, http.StatusNotFound, "not_found", "no such sign-in provider")
				return
			} else if err != nil {
				s.internalError(w, "get sign-in provider", err)
				return
			}
			if ownerOnly(p) && !isOwner {
				writeError(w, http.StatusForbidden, "forbidden", "only the owner can change a provider that may make admins or skips two-factor sign-in")
				return
			}
		}
		oldIssuer, oldToken := p.Issuer, p.TokenURL
		if in.Name != nil {
			p.Name = strings.TrimSpace(*in.Name)
		}
		if in.Issuer != nil {
			p.Issuer = strings.TrimSpace(*in.Issuer)
		}
		if in.ClientID != nil {
			p.ClientID = strings.TrimSpace(*in.ClientID)
		}
		if in.Scopes != nil {
			p.Scopes = strings.Join(strings.Fields(*in.Scopes), " ")
		}
		if in.Enabled != nil {
			p.Enabled = *in.Enabled
		}
		if in.AllowCreate != nil {
			p.AllowCreate = *in.AllowCreate
		}
		if in.AllowAdmin != nil {
			p.AllowAdmin = *in.AllowAdmin
		}
		if in.Enforces2FA != nil {
			p.Enforces2FA = *in.Enforces2FA
		}
		if in.MFAACR != nil {
			p.MFAACR = strings.Join(strings.Fields(*in.MFAACR), " ")
		}
		mapping := sso.ParseMapping(p.Mapping)
		if in.Mapping != nil {
			mapping = *in.Mapping
		}
		switch {
		case !validText(p.Name, 60):
			writeError(w, http.StatusUnprocessableEntity, "invalid", "the name must be 1 to 60 characters")
			return
		case !validText(p.ClientID, 255):
			writeError(w, http.StatusUnprocessableEntity, "invalid", "the client ID must be 1 to 255 characters")
			return
		case !validScopes(p.Scopes):
			writeError(w, http.StatusUnprocessableEntity, "invalid", "scopes are words separated by spaces, \"openid\" among them")
			return
		case p.MFAACR != "" && !validScopes("openid "+p.MFAACR):
			writeError(w, http.StatusUnprocessableEntity, "invalid", "assurance levels are words separated by spaces")
			return
		}
		if u, err := sso.CheckURL(p.Issuer); err != nil || u.RawQuery != "" || len(p.Issuer) > 500 {
			msg := "the issuer must be an https address without a query"
			if err != nil {
				msg = err.Error()
			}
			writeError(w, http.StatusUnprocessableEntity, "invalid", msg)
			return
		}
		// Groups that make admins, and trusting the provider's second factor,
		// are the owner's decisions (as making admins is).
		if (p.AllowAdmin || p.Enforces2FA || p.MFAACR != "" || mapping.GivesAdmin()) && !isOwner {
			writeError(w, http.StatusForbidden, "forbidden", "only the owner can let groups make admins or skip two-factor sign-in")
			return
		}
		libs, err := s.Store.Libraries().List(ctx)
		if err != nil {
			s.internalError(w, "libraries", err)
			return
		}
		known := func(id string) bool {
			return slices.ContainsFunc(libs, func(l *domain.Library) bool { return l.ID == id })
		}
		if err := mapping.Validate(p.AllowAdmin, known); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid", err.Error())
			return
		}
		p.Mapping = mustJSON(mapping)

		newSecret := in.ClientSecret != nil && *in.ClientSecret != ""
		switch {
		case in.ClearSecret:
			p.SecretEnc = ""
		case newSecret:
			if s.Auth.Secrets == nil {
				writeError(w, http.StatusServiceUnavailable, "unavailable", "the server cannot store secrets (no secret key)")
				return
			}
			if len(*in.ClientSecret) > 1000 {
				writeError(w, http.StatusUnprocessableEntity, "invalid", "the client secret is too long")
				return
			}
			enc, err := s.Auth.Secrets.Encrypt(*in.ClientSecret)
			if err != nil {
				s.internalError(w, "encrypt client secret", err)
				return
			}
			p.SecretEnc = enc
		}

		if create || p.Issuer != oldIssuer || in.Rediscover {
			ep, err := sso.Discover(ctx, s.SSO.HTTPClient(), p.Issuer)
			if err != nil {
				detail := err.Error()
				if de := (*sso.DiscoveryError)(nil); errors.As(err, &de) && de.Err != nil {
					detail += ": " + de.Err.Error()
				}
				s.Log.Warn("single sign-on discovery failed", "issuer", p.Issuer, "err", detail)
				writeError(w, http.StatusUnprocessableEntity, "discovery_failed", err.Error())
				return
			}
			p.AuthURL, p.TokenURL, p.JWKSURL, p.Algorithms = ep.AuthURL, ep.TokenURL, ep.JWKSURL, mustJSON(ep.Algorithms)
		}
		// The secret goes only to the token endpoint it was entered for.
		if !create && p.TokenURL != oldToken && p.SecretEnc != "" && !newSecret {
			writeError(w, http.StatusUnprocessableEntity, "secret_required",
				"the provider's token address changed: enter the client secret again")
			return
		}
		p.UpdatedAt = now
		var unlinked int64
		err = s.Store.InTx(ctx, func(tx db.Repos) error {
			if create {
				return tx.OIDC().InsertProvider(ctx, p)
			}
			if p.Issuer != oldIssuer {
				// Identities belong to the issuer they came from: a provider
				// pointed elsewhere must not sign anyone in as before.
				var err error
				if unlinked, err = tx.OIDC().DeleteProviderIdentities(ctx, p.ID); err != nil {
					return err
				}
			}
			return tx.OIDC().UpdateProvider(ctx, p)
		})
		if err != nil {
			s.internalError(w, "save sign-in provider", err)
			return
		}
		s.SSO.Forget(p.ID)
		msg := "Sign-in provider " + p.Name + " saved by " + me.Username
		if unlinked > 0 {
			msg += "; its issuer changed, so " + itoa(unlinked) + " linked accounts were unlinked"
		}
		s.Activity.Add(ctx, me.ID, "warn", "settings.sso", msg, map[string]any{"provider": p.ID, "issuer": p.Issuer,
			"allowCreate": p.AllowCreate, "allowAdmin": p.AllowAdmin, "enforces2fa": p.Enforces2FA, "mfaAcr": p.MFAACR})
		code := http.StatusOK
		if create {
			code = http.StatusCreated
		}
		writeJSON(w, code, toProviderJSON(p))
	}
}

func (s *server) deleteOIDCProvider(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	me := principal(r).User
	p, err := s.Store.OIDC().GetProvider(ctx, r.PathValue("id"))
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no such sign-in provider")
		return
	} else if err != nil {
		s.internalError(w, "get sign-in provider", err)
		return
	}
	if ownerOnly(p) && me.Role != domain.RoleOwner {
		writeError(w, http.StatusForbidden, "forbidden", "only the owner can remove a provider that may make admins or skips two-factor sign-in")
		return
	}
	if err := s.Store.OIDC().DeleteProvider(ctx, p.ID); err != nil {
		s.internalError(w, "delete sign-in provider", err)
		return
	}
	s.SSO.Forget(p.ID)
	s.Activity.Add(ctx, me.ID, "warn", "settings.sso", "Sign-in provider "+p.Name+" removed by "+me.Username, map[string]any{"provider": p.ID})
	w.WriteHeader(http.StatusNoContent)
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// ── sign-in ──────────────────────────────────────────────────────────────

// enabledProvider finds a provider people may sign in with now.
func (s *server) enabledProvider(ctx context.Context, id string) (*domain.OIDCProvider, error) {
	p, err := s.Store.OIDC().GetProvider(ctx, id)
	if err != nil {
		return nil, err
	}
	if !p.Enabled {
		return nil, db.ErrNotFound
	}
	return p, nil
}

type oidcButton struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *server) oidcButtons(ctx context.Context) ([]oidcButton, error) {
	out := []oidcButton{}
	if s.publicURL(ctx) == "" {
		return out, nil
	}
	list, err := s.Store.OIDC().ListProviders(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range list {
		if p.Enabled {
			out = append(out, oidcButton{p.ID, p.Name})
		}
	}
	return out, nil
}

// oidcPublicProviders lists the sign-in buttons (before sign-in).
func (s *server) oidcPublicProviders(w http.ResponseWriter, r *http.Request) {
	list, err := s.oidcButtons(r.Context())
	if err != nil {
		s.internalError(w, "list sign-in providers", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": list, "publicUrl": s.publicURL(r.Context())})
}

func setOIDCCookie(w http.ResponseWriter, r *http.Request, name, value string, lax bool) {
	same := http.SameSiteStrictMode
	if lax {
		same = http.SameSiteLaxMode
	}
	maxAge := int(sso.FlowTTL / time.Second)
	if value == "" {
		maxAge = -1
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: oidcCookiePath, HttpOnly: true,
		Secure: forwarded.HTTPS(r), SameSite: same, MaxAge: maxAge})
}

// beginOIDC sends the browser to a provider: it answers with the address
// to go to, and sets the flow cookie.
func (s *server) beginOIDC(w http.ResponseWriter, r *http.Request, p *domain.OIDCProvider, f sso.Flow) {
	redirect, ok := s.oidcRedirectURI(w, r)
	if !ok {
		return
	}
	f.ProviderID, f.RedirectURI = p.ID, redirect
	f.Nonce, f.Verifier = sso.NewSecret(), sso.NewSecret()
	f.Return = sso.ReturnPath(f.Return)
	now := time.Now()
	state, err := s.SSO.Flows.Put(f, clientIP(r), now)
	if errors.Is(err, sso.ErrTooMany) {
		writeError(w, http.StatusTooManyRequests, "rate_limited", err.Error())
		return
	}
	if err != nil {
		s.internalError(w, "start sign-in", err)
		return
	}
	// Linking and confirming happen at a provider that may remember someone
	// else (a shared computer): those ask the person to sign in there again.
	to, err := s.SSO.AuthURL(p, redirect, state, f.Nonce, f.Verifier, f.LinkUserID != "")
	if err != nil {
		s.SSO.Flows.Take(state, now)
		s.Log.Warn("single sign-on cannot start", "provider", p.Name, "err", err)
		writeError(w, http.StatusServiceUnavailable, "sso_unavailable", "this provider cannot be used now; ask an admin to check it")
		return
	}
	setOIDCCookie(w, r, oidcFlowCookie, state, true)
	writeJSON(w, http.StatusOK, map[string]string{"url": to})
}

func (s *server) oidcStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider string          `json:"provider"`
		Return   string          `json:"return"`
		Device   auth.DeviceInfo `json:"device"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	p, err := s.enabledProvider(r.Context(), req.Provider)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no such sign-in provider")
		return
	} else if err != nil {
		s.internalError(w, "get sign-in provider", err)
		return
	}
	s.beginOIDC(w, r, p, sso.Flow{Return: req.Return, Device: req.Device})
}

// oidcFail ends a callback that went wrong: logged without any token, and
// the browser goes back with a short error code to show.
func (s *server) oidcFail(w http.ResponseWriter, r *http.Request, ret, code, reason string, p *domain.OIDCProvider, userID string) {
	name := "(unknown provider)"
	data := map[string]any{"ip": clientIP(r), "reason": code}
	if p != nil {
		name = p.Name
		data["provider"] = p.ID
	}
	s.Activity.Add(r.Context(), userID, "warn", "auth.sso_failed", "Single sign-on with "+name+" failed: "+reason, data)
	http.Redirect(w, r, sso.WithParam(ret, "sso_error", code), http.StatusFound)
}

// oidcCallback is where the provider sends the browser back.
func (s *server) oidcCallback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	state := q.Get("state")
	c, cerr := r.Cookie(oidcFlowCookie)
	if state == "" || cerr != nil || !auth.EqualSecret(c.Value, state) {
		// Anyone can open this address: no activity entry for it, and the
		// cookie stays, so a forged answer cannot end this browser's own
		// sign-in under way.
		s.Log.Info("single sign-on answer refused: not a sign-in started in this browser", "ip", clientIP(r))
		http.Redirect(w, r, sso.WithParam("/", "sso_error", "state"), http.StatusFound)
		return
	}
	setOIDCCookie(w, r, oidcFlowCookie, "", true)
	f, ok := s.SSO.Flows.Take(state, time.Now())
	if !ok {
		s.Log.Info("single sign-on answer refused: the sign-in expired or was already used", "ip", clientIP(r))
		http.Redirect(w, r, sso.WithParam("/", "sso_error", "state"), http.StatusFound)
		return
	}
	ret := f.Return
	p, err := s.enabledProvider(ctx, f.ProviderID)
	if err != nil {
		s.oidcFail(w, r, ret, "unavailable", "the provider was removed or switched off", nil, f.LinkUserID)
		return
	}
	// RFC 9207: a provider that names itself must be the one asked.
	if iss := q.Get("iss"); iss != "" && iss != p.Issuer {
		s.oidcFail(w, r, ret, "issuer", "the answer came from another issuer", p, f.LinkUserID)
		return
	}
	if e := q.Get("error"); e != "" {
		s.oidcFail(w, r, ret, "denied", "the provider refused ("+clipText(e, 64)+")", p, f.LinkUserID)
		return
	}
	code := q.Get("code")
	if code == "" || len(code) > 4096 {
		s.oidcFail(w, r, ret, "denied", "no authorization code", p, f.LinkUserID)
		return
	}
	claims, err := s.SSO.Exchange(ctx, p, f.RedirectURI, code, f.Verifier, f.Nonce)
	if err != nil {
		s.Log.Warn("single sign-on failed", "provider", p.Name, "err", err)
		s.oidcFail(w, r, ret, "token", err.Error(), p, f.LinkUserID)
		return
	}
	ident, err := s.Store.OIDC().GetIdentity(ctx, p.ID, p.Issuer, claims.Subject)
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		s.internalError(w, "find identity", err)
		return
	}
	if f.LinkUserID != "" && f.Reauth {
		s.oidcReauthed(w, r, p, f, claims, ident)
		return
	}
	if f.LinkUserID != "" {
		s.oidcLinkSignedIn(w, r, p, f, claims, ident)
		return
	}
	if ident != nil {
		u, err := s.Store.Users().Get(ctx, ident.UserID)
		if err != nil {
			s.internalError(w, "get user", err)
			return
		}
		if u.Disabled {
			s.oidcFail(w, r, ret, "disabled", "the account "+u.Username+" is switched off", p, u.ID)
			return
		}
		// A provider trusted for the second factor stands for ours only when
		// its token shows one was used. Otherwise the account's own is asked
		// for; an account that must have one and has none is refused.
		switch {
		case p.Enforces2FA && claims.ProvesMFA(p.MFAACR):
		case s.Auth.HasTOTP(ctx, u.ID):
			s.oidcChoice(w, r, sso.Choice{ProviderID: p.ID, Issuer: p.Issuer, Subject: claims.Subject,
				Label: claims.Label(), Return: ret, Device: f.Device, UserID: u.ID})
			return
		case p.Enforces2FA && s.needsTwoFactor(r, u):
			s.oidcFail(w, r, ret, "mfa", "the provider's answer shows no second factor, and "+u.Username+" has none here", p, u.ID)
			return
		}
		raw, _, err := s.Auth.Issue(ctx, u, f.Device, clientIP(r), "signed in with "+p.Name)
		if err != nil {
			s.oidcFail(w, r, ret, "disabled", err.Error(), p, u.ID)
			return
		}
		_ = s.Store.OIDC().TouchIdentity(ctx, ident.ID, db.Now())
		setSessionCookie(w, r, raw)
		http.Redirect(w, r, ret, http.StatusFound)
		return
	}
	// Someone new to this server (as far as this provider goes). They are
	// never matched to an account by e-mail or name: they link one with its
	// password, or get a new one if the admin allows that.
	s.oidcChoice(w, r, sso.Choice{ProviderID: p.ID, Issuer: p.Issuer, Subject: claims.Subject, Label: claims.Label(),
		Name: claims.Name, Username: sso.SuggestUsername(claims), Groups: claims.Groups, Return: ret, Device: f.Device})
}

func clipText(s string, n int) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= n {
			break
		}
		if r >= 0x20 && r != 0x7f {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// oidcLinkSignedIn finishes a link someone signed in started in Account.
func (s *server) oidcLinkSignedIn(w http.ResponseWriter, r *http.Request, p *domain.OIDCProvider, f sso.Flow, claims *sso.Claims, ident *domain.OIDCIdentity) {
	ctx := r.Context()
	ret := f.Return
	// The session that asked (after its password) must still be valid.
	u, err := s.Store.Users().Get(ctx, f.LinkUserID)
	if err != nil || u.Disabled || !s.tokenLive(ctx, u.ID, f.LinkTokenID) {
		s.oidcFail(w, r, ret, "session", "the session that asked for the link ended", p, f.LinkUserID)
		return
	}
	// Asked to sign in again (prompt=login): a provider that says when the
	// person did must say it was just now.
	if !claims.AuthTime.IsZero() && !claims.FreshSignIn(time.Now()) {
		s.oidcFail(w, r, ret, "stale", "the provider did not ask "+claims.Label()+" to sign in again", p, u.ID)
		return
	}
	linked := sso.WithParam(sso.WithParam(ret, "sso", "linked"), "sso_label", claims.Label())
	if ident != nil {
		if ident.UserID == u.ID {
			http.Redirect(w, r, linked, http.StatusFound)
			return
		}
		s.oidcFail(w, r, ret, "taken", "that identity is linked to another account", p, u.ID)
		return
	}
	err = s.Store.OIDC().InsertIdentity(ctx, &domain.OIDCIdentity{UserID: u.ID, ProviderID: p.ID, Issuer: p.Issuer,
		Subject: claims.Subject, Label: claims.Label(), CreatedAt: db.Now()})
	if errors.Is(err, db.ErrConflict) {
		s.oidcFail(w, r, ret, "already", "the account is linked to another identity at this provider", p, u.ID)
		return
	}
	if err != nil {
		s.internalError(w, "link identity", err)
		return
	}
	s.Activity.Add(ctx, u.ID, "warn", "auth.sso_linked", u.Username+" linked their account to "+claims.Label()+" at "+p.Name,
		map[string]any{"provider": p.ID, "ip": clientIP(r)})
	http.Redirect(w, r, linked, http.StatusFound)
}

// oidcReauthed finishes a confirmation at the provider, for an account
// without a password: the same person, signed in there just now. For a few
// minutes the session may then change what a password would guard.
func (s *server) oidcReauthed(w http.ResponseWriter, r *http.Request, p *domain.OIDCProvider, f sso.Flow, claims *sso.Claims, ident *domain.OIDCIdentity) {
	ctx := r.Context()
	ret := f.Return
	u, err := s.Store.Users().Get(ctx, f.LinkUserID)
	if err != nil || u.Disabled || !s.tokenLive(ctx, u.ID, f.LinkTokenID) {
		s.oidcFail(w, r, ret, "session", "the session that asked to confirm ended", p, f.LinkUserID)
		return
	}
	if ident == nil || ident.UserID != u.ID {
		s.oidcFail(w, r, ret, "mismatch", "someone else signed in at the provider ("+claims.Label()+")", p, u.ID)
		return
	}
	if !claims.FreshSignIn(time.Now()) {
		s.oidcFail(w, r, ret, "stale", "the provider did not say that "+claims.Label()+" signed in just now", p, u.ID)
		return
	}
	s.SSO.Reauths.Grant(f.LinkTokenID, u.ID, time.Now())
	_ = s.Store.OIDC().TouchIdentity(ctx, ident.ID, db.Now())
	s.Activity.Add(ctx, u.ID, "info", "auth.sso_confirmed", u.Username+" confirmed it is them at "+p.Name,
		map[string]any{"provider": p.ID, "ip": clientIP(r)})
	http.Redirect(w, r, sso.WithParam(ret, "sso", "confirmed"), http.StatusFound)
}

// ssoConfirmed reports whether the request's session was just confirmed at
// a provider (accounts without a password).
func (s *server) ssoConfirmed(r *http.Request) bool {
	p := principal(r)
	return p.Token != nil && !s.SSO.Reauths.Until(p.Token.ID, p.User.ID, time.Now()).IsZero()
}

func reauthRequired(w http.ResponseWriter) {
	writeError(w, http.StatusForbidden, "reauth_required",
		"this account has no password: confirm it is you at your sign-in provider first")
}

// confirmMyOIDC sends someone without a password to a linked provider to
// sign in again, in place of typing their password.
func (s *server) confirmMyOIDC(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider string          `json:"provider"`
		Return   string          `json:"return"`
		Device   auth.DeviceInfo `json:"device"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	pr := principal(r)
	if pr.User.HasPassword() {
		writeError(w, http.StatusConflict, "has_password", "confirm with your password")
		return
	}
	p, err := s.enabledProvider(ctx, req.Provider)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no such sign-in provider")
		return
	} else if err != nil {
		s.internalError(w, "get sign-in provider", err)
		return
	}
	ids, err := s.Store.OIDC().ListIdentities(ctx, pr.User.ID)
	if err != nil {
		s.internalError(w, "list identities", err)
		return
	}
	if !slices.ContainsFunc(ids, func(i *domain.OIDCIdentity) bool { return i.ProviderID == p.ID && i.Issuer == p.Issuer }) {
		writeError(w, http.StatusConflict, "not_linked", "your account is not linked to "+p.Name)
		return
	}
	if pr.Token == nil {
		writeError(w, http.StatusForbidden, "forbidden", "sign in with a session to confirm")
		return
	}
	ret := req.Return
	if ret == "" {
		ret = "/account"
	}
	// Marked, so the page that asked shows the answer.
	ret = sso.WithParam(ret, "sso_for", "confirm")
	s.beginOIDC(w, r, p, sso.Flow{Return: ret, Device: req.Device, LinkUserID: pr.User.ID, LinkTokenID: pr.Token.ID, Reauth: true})
}

func (s *server) tokenLive(ctx context.Context, userID, tokenID string) bool {
	toks, err := s.Store.Tokens().ListByUser(ctx, userID)
	if err != nil {
		return false
	}
	now := db.Now()
	return slices.ContainsFunc(toks, func(t *domain.Token) bool { return t.ID == tokenID && t.Usable(now) })
}

// oidcChoice keeps what the provider said and sends the browser back to
// choose: link an account, make one, or give the second factor.
func (s *server) oidcChoice(w http.ResponseWriter, r *http.Request, c sso.Choice) {
	secret, err := s.SSO.Choices.Put(c, clientIP(r), time.Now())
	if err != nil {
		http.Redirect(w, r, sso.WithParam(c.Return, "sso_error", "busy"), http.StatusFound)
		return
	}
	setOIDCCookie(w, r, oidcChoiceCookie, secret, false)
	http.Redirect(w, r, sso.WithParam(c.Return, "sso", "continue"), http.StatusFound)
}

// choice returns what waits for this browser, answering when nothing does.
func (s *server) choice(w http.ResponseWriter, r *http.Request) (string, sso.Choice, *domain.OIDCProvider, bool) {
	c, err := r.Cookie(oidcChoiceCookie)
	if err != nil {
		writeError(w, http.StatusNotFound, "no_choice", "nothing is waiting; sign in again")
		return "", sso.Choice{}, nil, false
	}
	ch, ok := s.SSO.Choices.Peek(c.Value, time.Now())
	if !ok {
		setOIDCCookie(w, r, oidcChoiceCookie, "", false)
		writeError(w, http.StatusNotFound, "no_choice", "nothing is waiting; sign in again")
		return "", sso.Choice{}, nil, false
	}
	p, err := s.enabledProvider(r.Context(), ch.ProviderID)
	if err != nil || p.Issuer != ch.Issuer {
		s.SSO.Choices.Take(c.Value, time.Now())
		setOIDCCookie(w, r, oidcChoiceCookie, "", false)
		writeError(w, http.StatusNotFound, "no_choice", "the provider was changed meanwhile; sign in again")
		return "", sso.Choice{}, nil, false
	}
	return c.Value, ch, p, true
}

func (s *server) getOIDCChoice(w http.ResponseWriter, r *http.Request) {
	_, c, p, ok := s.choice(w, r)
	if !ok {
		return
	}
	kind := "account"
	if c.UserID != "" {
		kind = "totp"
	}
	writeJSON(w, http.StatusOK, map[string]any{"provider": p.Name, "kind": kind, "label": c.Label, "name": c.Name,
		"username": c.Username, "allowCreate": p.AllowCreate && c.UserID == ""})
}

func (s *server) cancelOIDCChoice(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(oidcChoiceCookie); err == nil {
		s.SSO.Choices.Take(c.Value, time.Now())
	}
	setOIDCCookie(w, r, oidcChoiceCookie, "", false)
	w.WriteHeader(http.StatusNoContent)
}

// finishOIDC signs the browser in after a choice.
func (s *server) finishOIDC(w http.ResponseWriter, r *http.Request, secret string, c sso.Choice, raw string, u *domain.User) {
	s.SSO.Choices.Take(secret, time.Now())
	setOIDCCookie(w, r, oidcChoiceCookie, "", false)
	setSessionCookie(w, r, raw)
	writeJSON(w, http.StatusOK, map[string]any{"user": toUserJSON(u), "return": sso.ReturnPath(c.Return)})
}

// signInError answers for a failed password or second-factor check.
func (s *server) signInError(w http.ResponseWriter, err error) {
	var rl *auth.RateLimitedError
	switch {
	case errors.As(err, &rl):
		w.Header().Set("Retry-After", retryAfter(rl.RetryAfter))
		writeError(w, http.StatusTooManyRequests, "rate_limited", rl.Error())
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, "invalid_credentials", err.Error())
	case errors.Is(err, auth.ErrAccountDisabled):
		writeError(w, http.StatusForbidden, "account_disabled", err.Error())
	case errors.Is(err, auth.ErrTOTPRequired):
		writeError(w, http.StatusUnauthorized, "totp_required", err.Error())
	case errors.Is(err, auth.ErrTOTPInvalid):
		writeError(w, http.StatusUnauthorized, "totp_invalid", err.Error())
	case errors.Is(err, auth.ErrTOTPUnreadable):
		writeError(w, http.StatusUnauthorized, "totp_unreadable", err.Error())
	case errors.Is(err, auth.ErrBusy):
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, "busy", err.Error())
	default:
		s.internalError(w, "single sign-on", err)
	}
}

// failedAttempt counts a wrong answer to a choice; after a few the choice
// is dropped and the person starts again at the provider.
func (s *server) failedAttempt(secret string, c sso.Choice) {
	c.Attempts++
	if c.Attempts >= maxChoiceAttempts {
		s.SSO.Choices.Take(secret, time.Now())
		return
	}
	s.SSO.Choices.Update(secret, c)
}

// linkOIDCChoice links the identity to an existing account, once its
// password (and second factor, if it has one) prove the person owns it.
func (s *server) linkOIDCChoice(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	secret, c, p, ok := s.choice(w, r)
	if !ok {
		return
	}
	if c.UserID != "" {
		writeError(w, http.StatusConflict, "wrong_step", "enter your second factor instead")
		return
	}
	ctx := r.Context()
	u, err := s.Auth.VerifyLogin(ctx, req.Username, req.Password, req.Code, clientIP(r))
	if err != nil {
		if errors.Is(err, auth.ErrInvalidCredentials) || errors.Is(err, auth.ErrTOTPInvalid) {
			s.failedAttempt(secret, c)
		}
		s.signInError(w, err)
		return
	}
	err = s.Store.OIDC().InsertIdentity(ctx, &domain.OIDCIdentity{UserID: u.ID, ProviderID: p.ID, Issuer: p.Issuer,
		Subject: c.Subject, Label: c.Label, CreatedAt: db.Now(), LastLoginAt: ptrNow()})
	if errors.Is(err, db.ErrConflict) {
		writeError(w, http.StatusConflict, "already_linked", "that account is already linked to someone else at "+p.Name)
		return
	}
	if err != nil {
		s.internalError(w, "link identity", err)
		return
	}
	s.Activity.Add(ctx, u.ID, "warn", "auth.sso_linked", u.Username+" linked their account to "+c.Label+" at "+p.Name,
		map[string]any{"provider": p.ID, "ip": clientIP(r)})
	raw, _, err := s.Auth.IssueAfterPassword(ctx, u, c.Device, clientIP(r), "signed in with "+p.Name)
	if err != nil {
		s.signInError(w, err)
		return
	}
	s.finishOIDC(w, r, secret, c, raw, u)
}

func ptrNow() *time.Time {
	t := db.Now()
	return &t
}

// createOIDCChoice makes a new account for someone the provider vouched
// for, when the admin allows it, with the role and libraries their groups
// map to.
func (s *server) createOIDCChoice(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	secret, c, p, ok := s.choice(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if c.UserID != "" || !p.AllowCreate {
		writeError(w, http.StatusForbidden, "no_new_accounts", "this provider cannot make new accounts here; link an existing one")
		return
	}
	grant, err := sso.ParseMapping(p.Mapping).Resolve(c.Groups, p.AllowAdmin)
	if errors.Is(err, sso.ErrNotInGroup) {
		writeError(w, http.StatusForbidden, "not_in_group", "your groups at "+p.Name+" do not give an account here")
		return
	}
	name := strings.TrimSpace(req.Username)
	if !sso.ValidUsername(name) {
		writeError(w, http.StatusUnprocessableEntity, "invalid", "a username is 1 to 64 plain letters, digits, '.', '_' or '-'")
		return
	}
	display := strings.TrimSpace(sso.CleanText(c.Name))
	if !validText(display, 100) {
		display = name
	}
	now := db.Now()
	// No password: the account signs in through the provider, and confirms
	// there before changing its sign-in settings (setting a password, too).
	u := &domain.User{ID: db.NewID(), Username: name, DisplayName: display, PasswordHash: domain.NoPassword, Role: grant.Role,
		AllLibraries: grant.AllLibraries, CreatedAt: now}
	if !u.Role.Valid() || u.Role == domain.RoleOwner || (u.Role == domain.RoleAdmin && !p.AllowAdmin) {
		u.Role = domain.RoleUser // Resolve never gives these; belt and braces
	}
	err = s.Store.InTx(ctx, func(tx db.Repos) error {
		// The provider must still allow it (an admin may have changed it).
		cur, err := tx.OIDC().GetProvider(ctx, p.ID)
		if err != nil || !cur.Enabled || !cur.AllowCreate || cur.Issuer != c.Issuer || (u.Role == domain.RoleAdmin && !cur.AllowAdmin) {
			return errProviderChanged
		}
		if err := tx.Users().Create(ctx, u); err != nil {
			return err
		}
		if !grant.AllLibraries {
			if err := tx.Users().SetLibraries(ctx, u.ID, grant.Libraries); err != nil {
				return err
			}
		}
		return tx.OIDC().InsertIdentity(ctx, &domain.OIDCIdentity{UserID: u.ID, ProviderID: p.ID, Issuer: p.Issuer,
			Subject: c.Subject, Label: c.Label, CreatedAt: now, LastLoginAt: &now})
	})
	switch {
	case errors.Is(err, errProviderChanged):
		writeError(w, http.StatusConflict, "no_new_accounts", "the provider was changed meanwhile; sign in again")
		return
	case errors.Is(err, db.ErrConflict):
		writeError(w, http.StatusConflict, "taken", "that username is taken; choose another, or link that account with its password")
		return
	case err != nil:
		s.internalError(w, "create account", err)
		return
	}
	s.Activity.Add(ctx, u.ID, "warn", "user.created", "Account "+u.Username+" ("+string(u.Role)+") created by single sign-on with "+p.Name+
		" for "+c.Label, map[string]any{"user": u.ID, "provider": p.ID, "ip": clientIP(r)})
	raw, _, err := s.Auth.Issue(ctx, u, c.Device, clientIP(r), "signed in with "+p.Name)
	if err != nil {
		s.signInError(w, err)
		return
	}
	s.finishOIDC(w, r, secret, c, raw, u)
}

var errProviderChanged = errors.New("the provider changed")

// totpOIDCChoice finishes a sign-in with the account's second factor.
func (s *server) totpOIDCChoice(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	secret, c, p, ok := s.choice(w, r)
	if !ok {
		return
	}
	if c.UserID == "" {
		writeError(w, http.StatusConflict, "wrong_step", "link or make an account first")
		return
	}
	ctx := r.Context()
	u, err := s.Store.Users().Get(ctx, c.UserID)
	if err != nil {
		s.internalError(w, "get user", err)
		return
	}
	if u.Disabled {
		s.signInError(w, auth.ErrAccountDisabled)
		return
	}
	// The identity must still be linked to this account.
	ident, err := s.Store.OIDC().GetIdentity(ctx, p.ID, p.Issuer, c.Subject)
	if err != nil || ident.UserID != u.ID {
		s.SSO.Choices.Take(secret, time.Now())
		writeError(w, http.StatusNotFound, "no_choice", "the identity was unlinked meanwhile; sign in again")
		return
	}
	if err := s.Auth.CheckSecondFactor(ctx, u, req.Code, clientIP(r)); err != nil {
		if errors.Is(err, auth.ErrTOTPInvalid) {
			s.failedAttempt(secret, c)
		}
		s.signInError(w, err)
		return
	}
	raw, _, err := s.Auth.Issue(ctx, u, c.Device, clientIP(r), "signed in with "+p.Name)
	if err != nil {
		s.signInError(w, err)
		return
	}
	_ = s.Store.OIDC().TouchIdentity(ctx, ident.ID, db.Now())
	s.finishOIDC(w, r, secret, c, raw, u)
}

// ── account: linked identities ───────────────────────────────────────────

func (s *server) myOIDC(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	me := principal(r).User
	ids, err := s.Store.OIDC().ListIdentities(ctx, me.ID)
	if err != nil {
		s.internalError(w, "list identities", err)
		return
	}
	provs, err := s.Store.OIDC().ListProviders(ctx)
	if err != nil {
		s.internalError(w, "list sign-in providers", err)
		return
	}
	names := map[string]string{}
	for _, p := range provs {
		names[p.ID] = p.Name
	}
	type identityJSON struct {
		ID           string     `json:"id"`
		ProviderID   string     `json:"providerId"`
		ProviderName string     `json:"providerName"`
		Label        string     `json:"label"`
		CreatedAt    time.Time  `json:"createdAt"`
		LastLoginAt  *time.Time `json:"lastLoginAt,omitempty"`
	}
	out := make([]identityJSON, len(ids))
	for i, id := range ids {
		out[i] = identityJSON{id.ID, id.ProviderID, names[id.ProviderID], id.Label, id.CreatedAt, id.LastLoginAt}
	}
	buttons, err := s.oidcButtons(ctx)
	if err != nil {
		s.internalError(w, "list sign-in providers", err)
		return
	}
	res := map[string]any{"identities": out, "providers": buttons, "publicUrl": s.publicURL(ctx),
		// An account made by single sign-on has no password until one is set:
		// it confirms at its provider instead.
		"hasPassword": me.HasPassword()}
	if pr := principal(r); pr.Token != nil {
		if until := s.SSO.Reauths.Until(pr.Token.ID, me.ID, time.Now()); !until.IsZero() {
			res["confirmedUntil"] = until
		}
	}
	writeJSON(w, http.StatusOK, res)
}

// linkMyOIDC starts linking a provider to the signed-in account. It asks
// for the password (and second factor) first, so a session left open, or a
// provider account someone else controls, cannot be slipped in.
func (s *server) linkMyOIDC(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider string          `json:"provider"`
		Password string          `json:"password"`
		Code     string          `json:"code"`
		Return   string          `json:"return"`
		Device   auth.DeviceInfo `json:"device"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	p, err := s.enabledProvider(r.Context(), req.Provider)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no such sign-in provider")
		return
	} else if err != nil {
		s.internalError(w, "get sign-in provider", err)
		return
	}
	if !s.reauthenticate(w, r, req.Password, req.Code) {
		return
	}
	pr := principal(r)
	ret := req.Return
	if ret == "" {
		ret = "/account"
	}
	s.beginOIDC(w, r, p, sso.Flow{Return: ret, Device: req.Device, LinkUserID: pr.User.ID, LinkTokenID: pr.Token.ID})
}

// unlinkAfterReset unlinks every single sign-on identity of an account whose
// second factor was reset, as a new password does: a provider account
// someone slipped in must not outlast the recovery. An account without a
// password keeps them, its only way in (setting it a password unlinks them).
func (s *server) unlinkAfterReset(w http.ResponseWriter, r *http.Request, u, by *domain.User, why string) bool {
	if !u.HasPassword() {
		return true
	}
	n, err := s.Store.OIDC().DeleteUserIdentities(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, "unlink identities", err)
		return false
	}
	s.noteUnlinked(r.Context(), u, by, n, why)
	return true
}

// noteUnlinked logs identities removed by a recovery.
func (s *server) noteUnlinked(ctx context.Context, u, by *domain.User, n int64, why string) {
	if n == 0 {
		return
	}
	s.Activity.Add(ctx, u.ID, "warn", "auth.sso_unlinked", "Single sign-on unlinked from "+u.Username+" ("+itoa(n)+"): "+why,
		map[string]any{"user": u.ID, "count": n, "by": by.ID})
}

func (s *server) unlinkMyOIDC(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	me := principal(r).User
	err := s.Store.OIDC().DeleteIdentity(ctx, r.PathValue("id"), me.ID)
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such linked sign-in")
	case err != nil:
		s.internalError(w, "unlink identity", err)
	default:
		s.Activity.Add(ctx, me.ID, "warn", "auth.sso_unlinked", me.Username+" unlinked a single sign-on identity",
			map[string]any{"identity": r.PathValue("id"), "ip": clientIP(r)})
		w.WriteHeader(http.StatusNoContent)
	}
}
