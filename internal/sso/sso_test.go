package sso_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"muncher/internal/domain"
	"muncher/internal/sso"
	"muncher/internal/sso/ssotest"
)

func providerOf(sp *ssotest.Provider) *domain.OIDCProvider {
	return &domain.OIDCProvider{ID: "p-" + sp.URL, Name: "Test", Issuer: sp.Issuer, ClientID: sp.ClientID,
		AuthURL: sp.URL + "/authorize", TokenURL: sp.URL + "/token", JWKSURL: sp.URL + "/jwks",
		Algorithms: `["RS256","ES256"]`, Enabled: true, Mapping: `{"claim":"groups"}`, UpdatedAt: time.Unix(1, 0)}
}

func claims(sp *ssotest.Provider, nonce string) map[string]any {
	now := time.Now()
	return map[string]any{"iss": sp.Issuer, "aud": sp.ClientID, "sub": "user-1", "exp": now.Add(5 * time.Minute).Unix(),
		"iat": now.Unix(), "nonce": nonce, "preferred_username": "anna", "groups": []any{"family", 7, "kids"}}
}

func TestVerifyIDToken(t *testing.T) {
	sp := ssotest.New(t)
	p := providerOf(sp)
	svc := &sso.Service{}
	now := time.Now()
	cases := []struct {
		name  string
		alg   string
		mut   func(c map[string]any)
		nonce string // the nonce the sign-in expects ("n1" when empty)
		ok    bool
	}{
		{name: "valid RS256", alg: "RS256", ok: true},
		{name: "valid ES256", alg: "ES256", ok: true},
		{name: "alg none", alg: "none"},
		{name: "HS256 keyed with the public key", alg: "HS256"},
		{name: "wrong audience", alg: "RS256", mut: func(c map[string]any) { c["aud"] = "someone-else" }},
		{name: "several audiences without azp", alg: "RS256", mut: func(c map[string]any) { c["aud"] = []string{sp.ClientID, "other"} }},
		{name: "several audiences, azp is us", alg: "RS256", ok: true,
			mut: func(c map[string]any) { c["aud"], c["azp"] = []string{sp.ClientID, "other"}, sp.ClientID }},
		{name: "azp is another client", alg: "RS256", mut: func(c map[string]any) { c["azp"] = "other" }},
		{name: "expired", alg: "RS256", mut: func(c map[string]any) { c["exp"] = now.Add(-2 * time.Minute).Unix() }},
		{name: "expired within the clock skew", alg: "RS256", ok: true, mut: func(c map[string]any) { c["exp"] = now.Add(-30 * time.Second).Unix() }},
		{name: "no expiry", alg: "RS256", mut: func(c map[string]any) { delete(c, "exp") }},
		{name: "issued in the future", alg: "RS256", mut: func(c map[string]any) { c["iat"] = now.Add(5 * time.Minute).Unix() }},
		{name: "no issue time", alg: "RS256", mut: func(c map[string]any) { delete(c, "iat") }},
		{name: "not valid yet", alg: "RS256", mut: func(c map[string]any) { c["nbf"] = now.Add(5 * time.Minute).Unix() }},
		{name: "wrong issuer", alg: "RS256", mut: func(c map[string]any) { c["iss"] = "https://evil.example.com" }},
		{name: "nonce of another sign-in", alg: "RS256", nonce: "n2"},
		{name: "no nonce in the token", alg: "RS256", mut: func(c map[string]any) { delete(c, "nonce") }},
		{name: "no subject", alg: "RS256", mut: func(c map[string]any) { c["sub"] = "" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := claims(sp, "n1")
			if tc.mut != nil {
				tc.mut(c)
			}
			sp.Set(func(p *ssotest.Provider) { p.Alg = tc.alg })
			nonce := tc.nonce
			if nonce == "" {
				nonce = "n1"
			}
			got, err := svc.VerifyIDToken(context.Background(), p, sp.Sign(c), nonce)
			if tc.ok != (err == nil) {
				t.Fatalf("ok = %v, err = %v", tc.ok, err)
			}
			if err != nil && !errors.Is(err, sso.ErrIDToken) {
				t.Fatalf("error %v is not ErrIDToken", err)
			}
			if tc.ok && (got.Subject != "user-1" || got.PreferredUsername != "anna" || !reflect.DeepEqual(got.Groups, []string{"family", "kids"})) {
				t.Fatalf("claims = %+v", got)
			}
		})
	}

	// A valid token with its payload changed no longer verifies.
	sp.Set(func(p *ssotest.Provider) { p.Alg = "RS256" })
	tok := sp.Sign(claims(sp, "n1"))
	parts := strings.Split(tok, ".")
	evil := claims(sp, "n1")
	evil["sub"] = "admin"
	b, _ := json.Marshal(evil)
	forged := parts[0] + "." + strings.TrimRight(b64(b), "=") + "." + parts[2]
	if _, err := svc.VerifyIDToken(context.Background(), p, forged, "n1"); err == nil {
		t.Fatal("a token with a changed payload was accepted")
	}
	if _, err := svc.VerifyIDToken(context.Background(), p, tok, ""); err == nil {
		t.Fatal("a token was accepted without a nonce to check")
	}
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// A token from one provider is no good for another, even when it claims
// the other's issuer (issuer mix-up).
func TestIssuerMixUp(t *testing.T) {
	a, b := ssotest.New(t), ssotest.New(t)
	pa := providerOf(a)
	svc := &sso.Service{}
	b.ClientID = a.ClientID
	// B's own token, presented as A's.
	if _, err := svc.VerifyIDToken(context.Background(), pa, b.Sign(claims(b, "n")), "n"); err == nil {
		t.Fatal("provider B's token accepted for provider A")
	}
	// B signs a token that claims to come from A.
	c := claims(b, "n")
	c["iss"] = a.Issuer
	if _, err := svc.VerifyIDToken(context.Background(), pa, b.Sign(c), "n"); err == nil {
		t.Fatal("a token signed by B but naming A's issuer was accepted")
	}
}

// Keys are cached, and fetched again when a token names a key not in the
// cache (the provider rotated its keys).
func TestKeyRotation(t *testing.T) {
	sp := ssotest.New(t)
	p := providerOf(sp)
	svc := &sso.Service{}
	for range 3 {
		if _, err := svc.VerifyIDToken(context.Background(), p, sp.Sign(claims(sp, "n")), "n"); err != nil {
			t.Fatal(err)
		}
	}
	if h := sp.Hits(); h != 1 {
		t.Fatalf("key set fetched %d times, want once", h)
	}
	sp.RotateKey(t)
	if _, err := svc.VerifyIDToken(context.Background(), p, sp.Sign(claims(sp, "n")), "n"); err != nil {
		t.Fatalf("a token signed with the new key: %v", err)
	}
	if h := sp.Hits(); h != 2 {
		t.Fatalf("key set fetched %d times, want twice", h)
	}
	// A key nobody published stays unknown.
	sp.Set(func(p *ssotest.Provider) { p.KeyID = "nobody" })
	if _, err := svc.VerifyIDToken(context.Background(), p, sp.Sign(claims(sp, "n")), "n"); err == nil {
		t.Fatal("a token naming an unknown key id was accepted")
	}
}

func TestCheckURL(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://id.example.com":          true,
		"https://id.example.com/realms/x": true,
		"http://localhost:8080":           true,
		"http://127.0.0.1:9000/x":         true,
		"http://[::1]:9000":               true,
		"http://id.example.com":           false,
		"http://192.168.1.5":              false,
		"ftp://id.example.com":            false,
		"https://user:pw@id.example.com":  false,
		"https://id.example.com/#x":       false,
		"id.example.com":                  false,
		"javascript:alert(1)":             false,
	} {
		if _, err := sso.CheckURL(raw); (err == nil) != ok {
			t.Errorf("CheckURL(%q) err = %v, want ok %v", raw, err, ok)
		}
	}
}

func TestDiscover(t *testing.T) {
	sp := ssotest.New(t)
	client := sso.NewClient()
	ep, err := sso.Discover(context.Background(), client, sp.Issuer)
	if err != nil {
		t.Fatal(err)
	}
	if ep.TokenURL != sp.URL+"/token" || ep.JWKSURL != sp.URL+"/jwks" || !reflect.DeepEqual(ep.Algorithms, []string{"RS256", "ES256"}) {
		t.Fatalf("endpoints = %+v", ep)
	}

	serve := func(doc func(self string) map[string]any) *httptest.Server {
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(doc(srv.URL))
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	good := func(self string) map[string]any {
		return map[string]any{"issuer": self, "authorization_endpoint": self + "/a", "token_endpoint": self + "/t", "jwks_uri": self + "/k"}
	}
	bad := map[string]func(self string) map[string]any{
		"another issuer": func(self string) map[string]any { d := good(self); d["issuer"] = "https://evil.example.com"; return d },
		"plain http elsewhere": func(self string) map[string]any {
			d := good(self)
			d["token_endpoint"] = "http://evil.example.com/token"
			return d
		},
		"no key set": func(self string) map[string]any { d := good(self); delete(d, "jwks_uri"); return d },
		"only none and HS256": func(self string) map[string]any {
			d := good(self)
			d["id_token_signing_alg_values_supported"] = []string{"none", "HS256"}
			return d
		},
		"no PKCE S256": func(self string) map[string]any {
			d := good(self)
			d["code_challenge_methods_supported"] = []string{"plain"}
			return d
		},
	}
	for name, doc := range bad {
		srv := serve(doc)
		if _, err := sso.Discover(context.Background(), client, srv.URL); err == nil {
			t.Errorf("%s: discovery accepted", name)
		}
	}
	// No discovery at all from a plain-http address elsewhere.
	if _, err := sso.Discover(context.Background(), client, "http://id.example.com"); err == nil {
		t.Error("discovery over plain http to another host")
	}

	// Answers are limited in size.
	huge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"issuer":"`))
		w.Write([]byte(strings.Repeat("x", 2<<20)))
		w.Write([]byte(`"}`))
	}))
	t.Cleanup(huge.Close)
	if _, err := sso.Discover(context.Background(), client, huge.URL); err == nil || !errors.Is(err, sso.ErrTooLarge) {
		t.Errorf("a huge discovery document: %v", err)
	}
	// What the parser says about an answer stays out of the message shown.
	junk := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"issuer": <script>secret-internal-detail`))
	}))
	t.Cleanup(junk.Close)
	if _, err := sso.Discover(context.Background(), client, junk.URL); err == nil ||
		err.Error() != "the provider's discovery document is not readable" || errors.Unwrap(err) == nil {
		t.Errorf("an unreadable discovery document: %v", err)
	}

	// No redirect to another host.
	other := serve(good)
	hop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(hop.Close)
	if _, err := sso.Discover(context.Background(), client, hop.URL); err == nil {
		t.Error("discovery followed a redirect to another host")
	}
}

func TestReturnPath(t *testing.T) {
	for in, want := range map[string]string{
		"":                              "/",
		"/":                             "/",
		"/link?code=BDFG-HJKL":          "/link?code=BDFG-HJKL",
		"/account#frag":                 "/account",
		"//evil.example.com":            "/",
		"///evil.example.com":           "/",
		"/\\evil.example.com":           "/",
		"/%2F%2Fevil.example.com":       "/",
		"/%2fevil.example.com":          "/",
		"/x/%2E%2E/admin":               "/",
		"/x/%2e./admin":                 "/",
		"/%5Cevil.example.com":          "/",
		"/%5cevil.example.com":          "/",
		"/search?q=a%20b":               "/search?q=a%20b",
		"https://evil.example.com/":     "/",
		"javascript:alert(1)":           "/",
		"evil.example.com":              "/",
		"/api/v1/auth/logout":           "/",
		"/x\r\nLocation: https://e/":    "/",
		"/x\ty":                         "/",
		"/" + strings.Repeat("a", 3000): "/",
	} {
		if got := sso.ReturnPath(in); got != want {
			t.Errorf("ReturnPath(%q) = %q, want %q", in, got, want)
		}
	}
	if got := sso.WithParam("/link?code=AB", "sso", "continue"); got != "/link?code=AB&sso=continue" {
		t.Errorf("WithParam = %q", got)
	}
	if got := sso.WithParam("//evil.example.com", "sso_error", "state"); got != "/?sso_error=state" {
		t.Errorf("WithParam on a foreign address = %q", got)
	}
}

func TestMapping(t *testing.T) {
	known := func(id string) bool { return id == "movies" || id == "kids" || id == "music" }
	m := sso.Mapping{Claim: "groups", DefaultRole: domain.RoleChild, DefaultLibraries: []string{"kids"}, Rules: []sso.Rule{
		{Group: "admins", Role: domain.RoleAdmin},
		{Group: "family", Role: domain.RoleUser, Libraries: []string{"movies"}},
		{Group: "music", Role: domain.RoleChild, Libraries: []string{"music"}},
	}}
	// Admin rules need the owner's allowance.
	if err := m.Validate(false, known); err == nil {
		t.Fatal("an admin rule validated without allowAdmin")
	}
	if err := m.Validate(true, known); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []sso.Mapping{
		{Rules: []sso.Rule{{Group: "x", Role: domain.RoleOwner}}},
		{DefaultRole: domain.RoleOwner},
		{DefaultRole: domain.RoleAdmin},
		{Rules: []sso.Rule{{Group: "x", Role: "superuser"}}},
		{Rules: []sso.Rule{{Group: "", Role: domain.RoleUser}}},
		{Rules: []sso.Rule{{Group: "x", Role: domain.RoleUser, Libraries: []string{"secret"}}}},
	} {
		if err := bad.Validate(true, known); err == nil {
			t.Errorf("mapping %+v validated", bad)
		}
	}

	grant := func(groups []string, allowAdmin bool) sso.Grant {
		g, err := m.Resolve(groups, allowAdmin)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	if g := grant([]string{"admins"}, true); g.Role != domain.RoleAdmin || !g.AllLibraries {
		t.Errorf("admins = %+v", g)
	}
	// The owner took the allowance back: the admin rule gives nothing.
	if g := grant([]string{"admins"}, false); g.Role != domain.RoleChild || g.AllLibraries || !reflect.DeepEqual(g.Libraries, []string{"kids"}) {
		t.Errorf("admins without allowAdmin = %+v", g)
	}
	if g := grant([]string{"family", "music"}, true); g.Role != domain.RoleUser || !reflect.DeepEqual(g.Libraries, []string{"movies", "music"}) {
		t.Errorf("family+music = %+v", g)
	}
	// Group names match exactly.
	if g := grant([]string{"Admins", "admins "}, true); g.Role != domain.RoleChild {
		t.Errorf("near-miss group names = %+v", g)
	}
	// Stored rules that could never validate still give nothing.
	forged := sso.Mapping{DefaultRole: domain.RoleAdmin, Rules: []sso.Rule{{Group: "x", Role: domain.RoleOwner}}}
	if g, _ := forged.Resolve([]string{"x"}, true); g.Role != domain.RoleUser {
		t.Errorf("a stored owner rule or admin default gave %+v", g)
	}
	strict := sso.Mapping{RequireGroup: true, Rules: []sso.Rule{{Group: "family", Role: domain.RoleUser}}}
	if _, err := strict.Resolve([]string{"strangers"}, false); !errors.Is(err, sso.ErrNotInGroup) {
		t.Errorf("requireGroup without a group: %v", err)
	}
}

func TestGroups(t *testing.T) {
	for raw, want := range map[string][]string{
		`["a","b"]`:          {"a", "b"},
		`"solo"`:             {"solo"},
		`[1, {"x":1}, "ok"]`: {"ok"},
		`{"a":1}`:            nil,
		`null`:               nil,
	} {
		if got := sso.Groups(json.RawMessage(raw)); !reflect.DeepEqual(got, want) {
			t.Errorf("Groups(%s) = %v, want %v", raw, got, want)
		}
	}
}

func TestWaiting(t *testing.T) {
	var w sso.Waiting[string]
	now := time.Now()
	k, err := w.Put("v", "1.2.3.4", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := w.Take("wrong", now); ok {
		t.Fatal("took a value with the wrong key")
	}
	if v, ok := w.Take(k, now); !ok || v != "v" {
		t.Fatal("could not take the value")
	}
	if _, ok := w.Take(k, now); ok {
		t.Fatal("took a value twice")
	}
	k, _ = w.Put("v", "1.2.3.4", now)
	if _, ok := w.Take(k, now.Add(sso.FlowTTL+time.Second)); ok {
		t.Fatal("took an expired value")
	}
	// One address with many waiting: its oldest goes, the newest is kept.
	var keys []string
	for i := range 25 {
		k, err := w.Put("v", "5.6.7.8", now.Add(time.Duration(i)*time.Millisecond))
		if err != nil {
			t.Fatalf("put %d: %v", i, err)
		}
		keys = append(keys, k)
	}
	for i, k := range keys {
		if _, ok := w.Peek(k, now); ok != (i >= 5) {
			t.Fatalf("value %d of 25 kept: %v", i, ok)
		}
	}
	// Another address loses nothing to it; a full store refuses.
	k, _ = w.Put("other", "9.9.9.9", now)
	var full sso.Waiting[string]
	for i := 0; ; i++ {
		if _, err := full.Put("v", "10.0."+itoa(i/250)+"."+itoa(i%250), now); err != nil {
			if !errors.Is(err, sso.ErrTooMany) || i != 2000 {
				t.Fatalf("after %d: %v", i, err)
			}
			break
		}
	}
	if v, ok := w.Take(k, now); !ok || v != "other" {
		t.Fatal("another address's value went")
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

func TestGrants(t *testing.T) {
	var g sso.Grants
	now := time.Now()
	if !g.Until("tok", "u1", now).IsZero() {
		t.Fatal("confirmed before anything")
	}
	g.Grant("tok", "u1", now)
	if got := g.Until("tok", "u1", now.Add(time.Minute)); !got.Equal(now.Add(sso.ReauthFor)) {
		t.Fatalf("until %v", got)
	}
	if !g.Until("tok", "u2", now).IsZero() || !g.Until("other", "u1", now).IsZero() {
		t.Fatal("a confirmation counts for another session or account")
	}
	if !g.Until("tok", "u1", now.Add(sso.ReauthFor+time.Second)).IsZero() {
		t.Fatal("a confirmation counts after it ran out")
	}
}

func TestClaims(t *testing.T) {
	now := time.Now()
	for name, tc := range map[string]struct {
		c   sso.Claims
		acr string
		ok  bool
	}{
		"otp":             {sso.Claims{AMR: []string{"pwd", "otp"}}, "", true},
		"mfa":             {sso.Claims{AMR: []string{"mfa"}}, "", true},
		"security key":    {sso.Claims{AMR: []string{"hwk"}}, "", true},
		"password":        {sso.Claims{AMR: []string{"pwd"}}, "", false},
		"pin alone":       {sso.Claims{AMR: []string{"pin"}}, "", false},
		"nothing":         {sso.Claims{}, "gold", false},
		"a named acr":     {sso.Claims{ACR: "gold"}, "silver gold", true},
		"another acr":     {sso.Claims{ACR: "bronze"}, "silver gold", false},
		"no acr named":    {sso.Claims{ACR: "gold"}, "", false},
		"a substring acr": {sso.Claims{ACR: "gol"}, "gold", false},
	} {
		if got := tc.c.ProvesMFA(tc.acr); got != tc.ok {
			t.Errorf("%s: ProvesMFA = %v", name, got)
		}
	}
	for name, tc := range map[string]struct {
		at time.Time
		ok bool
	}{
		"just now":          {now.Add(-10 * time.Second), true},
		"four minutes ago":  {now.Add(-4 * time.Minute), true},
		"ten minutes ago":   {now.Add(-10 * time.Minute), false},
		"not said":          {time.Time{}, false},
		"in the future":     {now.Add(10 * time.Minute), false},
		"within clock skew": {now.Add(30 * time.Second), true},
	} {
		c := sso.Claims{AuthTime: tc.at}
		if got := c.FreshSignIn(now); got != tc.ok {
			t.Errorf("%s: FreshSignIn = %v", name, got)
		}
	}
}

func TestNames(t *testing.T) {
	if got := sso.CleanText("ann‮agnp.exe​\x00⁦x"); got != "annagnp.exex" {
		t.Errorf("CleanText = %q", got)
	}
	for name, ok := range map[string]bool{
		"anna": true, "anna.k_1-2": true, "Anna": true,
		"аnna": false, "anna@home": false, "an na": false, "ann​a": false, "": false, "ánna": false,
	} {
		if sso.ValidUsername(name) != ok {
			t.Errorf("ValidUsername(%q) = %v", name, !ok)
		}
	}
	for want, c := range map[string]sso.Claims{
		"anna.k":     {PreferredUsername: "anna.k"},
		"anna":       {PreferredUsername: "аnna", Email: "anna@example.com"}, // a Cyrillic а first
		"Anna.Maria": {PreferredUsername: "ánna", Name: "Anna Maria"},
		"":           {PreferredUsername: "ánna", Name: "Ánna"},
	} {
		if got := sso.SuggestUsername(&c); got != want {
			t.Errorf("SuggestUsername(%+v) = %q, want %q", c, got, want)
		}
	}
}

func TestTokenSignInDetails(t *testing.T) {
	sp := ssotest.New(t)
	p := providerOf(sp)
	at := time.Now().Add(-time.Minute).Unix()
	c := claims(sp, "n1")
	c["auth_time"], c["amr"], c["acr"], c["name"] = at, []string{"pwd", "hwk"}, "gold", "Anna‮ Admin⁩"
	got, err := (&sso.Service{}).VerifyIDToken(context.Background(), p, sp.Sign(c), "n1")
	if err != nil {
		t.Fatal(err)
	}
	if got.AuthTime.Unix() != at || !reflect.DeepEqual(got.AMR, []string{"pwd", "hwk"}) || got.ACR != "gold" || got.Name != "Anna Admin" {
		t.Fatalf("claims = %+v", got)
	}
	if !got.FreshSignIn(time.Now()) || !got.ProvesMFA("") {
		t.Fatal("a fresh sign-in with a security key is not seen as one")
	}
}

func TestAuthURL(t *testing.T) {
	sp := ssotest.New(t)
	p := providerOf(sp)
	svc := &sso.Service{}
	for _, fresh := range []bool{false, true} {
		u, err := svc.AuthURL(p, "https://media.example.com/api/v1/auth/oidc/callback", "st", "no", "verifier", fresh)
		if err != nil {
			t.Fatal(err)
		}
		q, _ := url.Parse(u)
		if (q.Query().Get("prompt") == "login") != fresh || (q.Query().Get("max_age") == "0") != fresh {
			t.Errorf("fresh=%v: %s", fresh, u)
		}
		if q.Query().Get("code_challenge_method") != "S256" || q.Query().Get("nonce") != "no" || q.Query().Get("state") != "st" {
			t.Errorf("request: %s", u)
		}
	}
}
