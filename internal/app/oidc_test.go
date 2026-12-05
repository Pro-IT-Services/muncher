package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"muncher/internal/sso/ssotest"
)

// browser is a web browser: its own cookies, and redirects are not
// followed, so each step of a single sign-on can be looked at.
func browser(t *testing.T, base string) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, base: base, http: &http.Client{Jar: jar, Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// ssoStart asks the server to start a sign-in and returns the provider's
// address the browser is sent to. Each browser is its own device.
func ssoStart(b *client, provider, ret string) string {
	b.t.Helper()
	out := b.do("POST", "/api/v1/auth/oidc/start", map[string]any{"provider": provider, "return": ret,
		"device": map[string]any{"id": fmt.Sprintf("browser-%p", b), "name": "Firefox on Linux", "client": "Muncher Web"}}, 200)
	return out["url"].(string)
}

// follow opens an address in the browser and returns where it is sent.
func follow(b *client, addr string) string {
	b.t.Helper()
	resp, err := b.http.Get(addr)
	if err != nil {
		b.t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		b.t.Fatalf("GET %s: status %d, want a redirect", addr, resp.StatusCode)
	}
	return resp.Header.Get("Location")
}

// ssoSignIn goes through the provider as someone with these claims and
// returns where the server sends the browser at the end.
func ssoSignIn(b *client, sp *ssotest.Provider, provider, ret string, claims map[string]any) string {
	b.t.Helper()
	return follow(b, sp.Authorize(b.t, ssoStart(b, provider, ret), claims))
}

func signedInAs(b *client) string {
	b.t.Helper()
	req, _ := http.NewRequest("GET", b.base+"/api/v1/auth/me", nil)
	resp, err := b.http.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return ""
	}
	var me map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&me)
	return me["username"].(string)
}

func mustContain(t *testing.T, what, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Fatalf("%s = %q, want it to contain %q", what, got, want)
	}
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// TestSingleSignOn runs OpenID Connect sign-in against a stand-in provider:
// setting it up (and who may), new accounts with groups mapped to roles,
// linking existing accounts only with their password, two-factor sign-in,
// a TV approved after signing in, and the attacks the design defends
// against (forged or replayed answers, bad tokens, issuer mix-up, e-mail
// collisions, open redirects, groups that would make admins or owners).
func TestSingleSignOn(t *testing.T) {
	owner, _, stop := setUp(t)
	defer stop()
	base := owner.base
	sp := ssotest.New(t)
	other := ssotest.New(t) // a second provider, for mix-ups and admin groups

	owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Kids", "kind": "movie", "paths": []string{t.TempDir()}}, 201)
	libs := owner.do("GET", "/api/v1/admin/oidc/providers", nil, 200)
	if len(libs["providers"].([]any)) != 0 || libs["publicUrl"] != "" {
		t.Fatalf("fresh server: %v", libs)
	}

	// No public address yet: no buttons, and sign-in cannot start.
	anon := browser(t, base)
	if p := anon.do("GET", "/api/v1/auth/oidc/providers", nil, 200)["providers"].([]any); len(p) != 0 {
		t.Fatalf("buttons without a public address: %v", p)
	}
	for _, bad := range []string{"ftp://media.example.com", "https://media.example.com/muncher", "https://u:p@media.example.com", "media"} {
		owner.do("PUT", "/api/v1/admin/settings/public-url", map[string]any{"publicUrl": bad}, 422)
	}
	pub := owner.do("PUT", "/api/v1/admin/settings/public-url", map[string]any{"publicUrl": base + "/"}, 200)
	if pub["publicUrl"] != base || pub["redirectUri"] != base+"/api/v1/auth/oidc/callback" {
		t.Fatalf("public address: %v", pub)
	}

	// ── setting providers up ──
	mapping := map[string]any{"rules": []map[string]any{{"group": "family", "role": "user", "allLibraries": true}}, "defaultRole": "child"}
	in := map[string]any{"name": "Home ID", "issuer": sp.Issuer, "clientId": sp.ClientID, "clientSecret": sp.ClientSecret,
		"allowCreate": true, "mapping": mapping}
	created := owner.do("POST", "/api/v1/admin/oidc/providers", in, 201)
	home := created["id"].(string)
	if created["hasSecret"] != true || created["tokenUrl"] != sp.URL+"/token" || strings.Contains(jsonText(created), sp.ClientSecret) {
		t.Fatalf("created: %v", created)
	}
	// Bad providers are refused before anything is stored.
	for name, change := range map[string]map[string]any{
		"plain http elsewhere": {"issuer": "http://id.example.com"},
		"no openid scope":      {"scopes": "profile email"},
		"an owner group":       {"mapping": map[string]any{"rules": []map[string]any{{"group": "x", "role": "owner"}}}},
		"admin not allowed":    {"mapping": map[string]any{"rules": []map[string]any{{"group": "x", "role": "admin"}}}},
		"wrong issuer":         {"issuer": sp.Issuer + "/other"},
		"unknown library":      {"mapping": map[string]any{"rules": []map[string]any{{"group": "x", "role": "user", "libraries": []string{"nope"}}}}},
	} {
		body := map[string]any{}
		for k, v := range in {
			body[k] = v
		}
		for k, v := range change {
			body[k] = v
		}
		if e := owner.do("POST", "/api/v1/admin/oidc/providers", body, 422); e["error"] == nil {
			t.Fatalf("%s: %v", name, e)
		}
	}

	// An admin (not the owner) may manage plain providers, but not let
	// groups make admins or trust a provider's second factor.
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "adm", "password": "admins long passphrase", "role": "admin"}, 201)
	adm := signIn(t, owner, "adm", "admins long passphrase")
	adm.enable2FA("admins long passphrase")
	for _, change := range []map[string]any{
		{"allowAdmin": true},
		{"enforces2fa": true},
		{"allowAdmin": true, "mapping": map[string]any{"rules": []map[string]any{{"group": "admins", "role": "admin"}}}},
	} {
		adm.do("PUT", "/api/v1/admin/oidc/providers/"+home, change, 403)
	}
	office := owner.do("POST", "/api/v1/admin/oidc/providers", map[string]any{"name": "Office", "issuer": other.Issuer,
		"clientId": other.ClientID, "clientSecret": other.ClientSecret, "allowCreate": true, "allowAdmin": true,
		"mapping": map[string]any{"requireGroup": true, "rules": []map[string]any{{"group": "admins", "role": "admin"}, {"group": "staff", "role": "user"}}}}, 201)["id"].(string)
	adm.do("PUT", "/api/v1/admin/oidc/providers/"+office, map[string]any{"name": "Mine now"}, 403)
	adm.do("DELETE", "/api/v1/admin/oidc/providers/"+office, nil, 403)
	adm.do("PUT", "/api/v1/admin/oidc/providers/"+home, map[string]any{"name": "Home"}, 200)

	// The secret is never returned, nor written to the activity log.
	list := owner.do("GET", "/api/v1/admin/oidc/providers", nil, 200)
	if txt := jsonText(list); strings.Contains(txt, sp.ClientSecret) || strings.Contains(txt, other.ClientSecret) || len(list["providers"].([]any)) != 2 {
		t.Fatalf("provider list: %s", txt)
	}
	buttons := anon.do("GET", "/api/v1/auth/oidc/providers", nil, 200)["providers"].([]any)
	if len(buttons) != 2 || buttons[0].(map[string]any)["name"] != "Home" {
		t.Fatalf("buttons: %v", buttons)
	}

	// ── a new person gets an account; then a TV is approved ──
	auth1 := ssoStart(anon, home, "/link")
	au, _ := url.Parse(auth1)
	if au.Query().Get("redirect_uri") != base+"/api/v1/auth/oidc/callback" || au.Query().Get("code_challenge_method") != "S256" {
		t.Fatalf("authorization request: %s", auth1)
	}
	anna := map[string]any{"sub": "u-anna", "preferred_username": "anna", "name": "Anna", "email": "anna@example.com", "groups": []string{"family", "admins", "owner"}}
	cb := sp.Authorize(t, auth1, anna)
	if loc := follow(anon, cb); loc != "/link?sso=continue" {
		t.Fatalf("after the provider: %s", loc)
	}
	// The same answer cannot be used twice.
	if loc := follow(anon, cb); !strings.Contains(loc, "sso_error=state") {
		t.Fatalf("replayed answer: %s", loc)
	}
	ch := anon.do("GET", "/api/v1/auth/oidc/choice", nil, 200)
	if ch["kind"] != "account" || ch["username"] != "anna" || ch["allowCreate"] != true || ch["provider"] != "Home" {
		t.Fatalf("choice: %v", ch)
	}
	made := anon.do("POST", "/api/v1/auth/oidc/choice/create", map[string]any{"username": "anna"}, 200)
	// Groups called admins or owner give nothing here: the family rule makes a user.
	if made["user"].(map[string]any)["role"] != "user" || made["return"] != "/link" || signedInAs(anon) != "anna" {
		t.Fatalf("new account: %v", made)
	}
	anon.do("GET", "/api/v1/auth/oidc/choice", nil, 404)

	code, start := withToken(t, base, "", "POST", "/api/v1/auth/device/start",
		map[string]any{"device": map[string]any{"id": "tv-1", "name": "Living room TV", "client": "Muncher TV"}})
	if code != 200 {
		t.Fatalf("device start: %d", code)
	}
	anon.do("POST", "/api/v1/auth/device/decide", map[string]any{"userCode": start["userCode"], "approve": true}, 200)
	if code, tok := withToken(t, base, "", "POST", "/api/v1/auth/device/poll", map[string]any{"deviceCode": start["deviceCode"]}); code != 200 {
		t.Fatalf("poll: %d %v", code, tok)
	} else if c, me := withToken(t, base, tok["token"].(string), "GET", "/api/v1/auth/me", nil); c != 200 || me["username"] != "anna" {
		t.Fatalf("the TV is %v", me)
	}

	// Next time anna is signed in straight away, wherever she was going.
	b2 := browser(t, base)
	if loc := ssoSignIn(b2, sp, home, "/account", anna); loc != "/account" || signedInAs(b2) != "anna" {
		t.Fatalf("second sign-in: %s", loc)
	}

	// ── answers that must be refused ──
	refused := func(name, wantErr string, setup func(), claims map[string]any) {
		t.Helper()
		b := browser(t, base)
		setup()
		loc := ssoSignIn(b, sp, home, "/", claims)
		sp.Set(func(p *ssotest.Provider) { p.Alg, p.Tamper, p.KeyID = "RS256", nil, "" })
		if !strings.Contains(loc, "sso_error="+wantErr) || signedInAs(b) != "" {
			t.Fatalf("%s: sent to %s, signed in as %q", name, loc, signedInAs(b))
		}
	}
	tamper := func(fn func(c map[string]any)) func() {
		return func() { sp.Set(func(p *ssotest.Provider) { p.Tamper = fn }) }
	}
	refused("nonce of another sign-in", "token", tamper(func(c map[string]any) { c["nonce"] = "something else" }), anna)
	refused("wrong audience", "token", tamper(func(c map[string]any) { c["aud"] = "another-client" }), anna)
	refused("expired", "token", tamper(func(c map[string]any) { c["exp"] = time.Now().Add(-time.Hour).Unix() }), anna)
	refused("another issuer", "token", tamper(func(c map[string]any) { c["iss"] = other.Issuer }), anna)
	refused("alg none", "token", func() { sp.Set(func(p *ssotest.Provider) { p.Alg = "none" }) }, anna)
	refused("HS256 with the public key", "token", func() { sp.Set(func(p *ssotest.Provider) { p.Alg = "HS256" }) }, anna)

	// A callback this browser did not start, or with its state changed.
	b3 := browser(t, base)
	cb = sp.Authorize(t, ssoStart(b3, home, "/"), anna)
	if loc := follow(browser(t, base), cb); !strings.Contains(loc, "sso_error=state") {
		t.Fatalf("someone else's answer: %s", loc)
	}
	if loc := follow(b3, strings.Replace(cb, "state=", "state=x", 1)); !strings.Contains(loc, "sso_error=state") || signedInAs(b3) != "" {
		t.Fatalf("a changed state: %s", loc)
	}
	// Neither ended b3's own sign-in: its cookie stayed.
	if loc := follow(b3, cb); loc != "/" || signedInAs(b3) != "anna" {
		t.Fatalf("b3's own answer after forged ones: %s", loc)
	}
	// RFC 9207: an answer naming another issuer (mix-up).
	b4 := browser(t, base)
	cb = sp.Authorize(t, ssoStart(b4, home, "/"), anna)
	if loc := follow(b4, cb+"&iss="+url.QueryEscape(other.Issuer)); !strings.Contains(loc, "sso_error=issuer") || signedInAs(b4) != "" {
		t.Fatalf("issuer mix-up: %s", loc)
	}
	// The provider refused.
	b5 := browser(t, base)
	state, _ := url.Parse(ssoStart(b5, home, "/"))
	if loc := follow(b5, base+"/api/v1/auth/oidc/callback?error=access_denied&state="+state.Query().Get("state")); !strings.Contains(loc, "sso_error=denied") {
		t.Fatalf("provider error: %s", loc)
	}
	// The browser must be at the public address.
	wrong := browser(t, strings.Replace(base, "127.0.0.1", "localhost", 1))
	if e := wrong.do("POST", "/api/v1/auth/oidc/start", map[string]any{"provider": home}, 409); e["error"].(map[string]any)["code"] != "wrong_address" {
		t.Fatalf("wrong address: %v", e)
	}

	// Return paths stay on this server.
	for _, ret := range []string{"https://evil.example.com/", "//evil.example.com", "/\\evil.example.com", "javascript:alert(1)", "/api/v1/auth/logout"} {
		b := browser(t, base)
		if loc := ssoSignIn(b, sp, home, ret, anna); loc != "/" {
			t.Fatalf("return %q: sent to %q", ret, loc)
		}
	}

	// ── an e-mail (or name) that matches an account links nothing ──
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "carl", "password": "carls long passphrase"}, 201)
	carlLocal := signIn(t, owner, "carl", "carls long passphrase")
	mallory := map[string]any{"sub": "u-mallory", "preferred_username": "carl", "email": "carl@example.com", "email_verified": true}
	bm := browser(t, base)
	if loc := ssoSignIn(bm, sp, home, "/", mallory); loc != "/?sso=continue" || signedInAs(bm) != "" {
		t.Fatalf("matching e-mail: %s, signed in as %q", loc, signedInAs(bm))
	}
	bm.do("POST", "/api/v1/auth/oidc/choice/create", map[string]any{"username": "carl"}, 409)
	bm.do("POST", "/api/v1/auth/oidc/choice/link", map[string]any{"username": "carl", "password": "wrong passphrase!"}, 401)
	bm.do("POST", "/api/v1/auth/oidc/choice/totp", map[string]any{"code": "123456"}, 409)
	if signedInAs(bm) != "" {
		t.Fatal("signed in without the password")
	}
	bm.do("DELETE", "/api/v1/auth/oidc/choice", nil, 204)
	bm.do("POST", "/api/v1/auth/oidc/choice/link", map[string]any{"username": "carl", "password": "carls long passphrase"}, 404)

	// Carl links his own identity: with his password, and his second factor.
	carlLocal.enable2FA("carls long passphrase")
	carl := map[string]any{"sub": "u-carl", "preferred_username": "carl.k"}
	bc := browser(t, base)
	ssoSignIn(bc, sp, home, "/", carl)
	if e := bc.do("POST", "/api/v1/auth/oidc/choice/link", map[string]any{"username": "carl", "password": "carls long passphrase"}, 401); e["error"].(map[string]any)["code"] != "totp_required" {
		t.Fatalf("link without the second factor: %v", e)
	}
	bc.do("POST", "/api/v1/auth/oidc/choice/link", map[string]any{"username": "carl", "password": "carls long passphrase", "code": carlLocal.recoveryCode()}, 200)
	if signedInAs(bc) != "carl" {
		t.Fatal("carl is not signed in after linking")
	}
	// The provider does not vouch for a second factor: carl is asked for his.
	bc2 := browser(t, base)
	if loc := ssoSignIn(bc2, sp, home, "/", carl); loc != "/?sso=continue" || signedInAs(bc2) != "" {
		t.Fatalf("carl with two-factor sign-in: %s", loc)
	}
	if ch := bc2.do("GET", "/api/v1/auth/oidc/choice", nil, 200); ch["kind"] != "totp" || ch["allowCreate"] != false {
		t.Fatalf("choice: %v", ch)
	}
	bc2.do("POST", "/api/v1/auth/oidc/choice/create", map[string]any{"username": "carl2"}, 403)
	bc2.do("POST", "/api/v1/auth/oidc/choice/totp", map[string]any{"code": "000000"}, 401)
	bc2.do("POST", "/api/v1/auth/oidc/choice/totp", map[string]any{"code": nextCode(carlLocal.totp)}, 200)
	if signedInAs(bc2) != "carl" {
		t.Fatal("carl is not signed in after his code")
	}
	// Once the owner marks the provider as asking for a second factor
	// itself, it is not asked again when the token shows one was used
	// (amr, or an assurance level the owner named); otherwise it still is.
	owner.do("PUT", "/api/v1/admin/oidc/providers/"+home, map[string]any{"enforces2fa": true, "mfaAcr": " gold  platinum "}, 200)
	for name, extra := range map[string]map[string]any{
		"amr otp":  {"amr": []string{"pwd", "otp"}},
		"amr hwk":  {"amr": []string{"hwk"}},
		"acr gold": {"acr": "gold"},
	} {
		claims := map[string]any{"sub": "u-carl", "preferred_username": "carl.k"}
		for k, v := range extra {
			claims[k] = v
		}
		bc3 := browser(t, base)
		if loc := ssoSignIn(bc3, sp, home, "/", claims); loc != "/" || signedInAs(bc3) != "carl" {
			t.Fatalf("%s, with a provider that enforces two-factor sign-in: %s", name, loc)
		}
	}
	for name, extra := range map[string]map[string]any{
		"no amr":       {},
		"password amr": {"amr": []string{"pwd"}},
		"pin alone":    {"amr": []string{"pin"}},
		"another acr":  {"acr": "silver"},
	} {
		claims := map[string]any{"sub": "u-carl", "preferred_username": "carl.k"}
		for k, v := range extra {
			claims[k] = v
		}
		bc3 := browser(t, base)
		if loc := ssoSignIn(bc3, sp, home, "/", claims); loc != "/?sso=continue" || signedInAs(bc3) != "" {
			t.Fatalf("%s: carl is not asked for his own code: %s", name, loc)
		}
	}
	if p := owner.do("GET", "/api/v1/admin/oidc/providers", nil, 200)["providers"].([]any)[0].(map[string]any); p["mfaAcr"] != "gold platinum" {
		t.Fatalf("mfaAcr: %v", p["mfaAcr"])
	}
	// Now only the owner may change the provider.
	adm.do("PUT", "/api/v1/admin/oidc/providers/"+home, map[string]any{"name": "Home 2"}, 403)
	owner.do("PUT", "/api/v1/admin/oidc/providers/"+home, map[string]any{"enforces2fa": false, "mfaAcr": ""}, 200)
	adm.do("PUT", "/api/v1/admin/oidc/providers/"+home, map[string]any{"mfaAcr": "bronze"}, 403)

	// ── linking from Account, and unlinking ──
	ids := carlLocal.do("GET", "/api/v1/me/oidc", nil, 200)
	idList := ids["identities"].([]any)
	if len(idList) != 1 || idList[0].(map[string]any)["label"] != "carl.k" || len(ids["providers"].([]any)) != 2 {
		t.Fatalf("carl's identities: %v", ids)
	}
	carlLocal.do("POST", "/api/v1/me/oidc/link", map[string]any{"provider": office, "password": "wrong passphrase!"}, 422)
	carlLocal.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	link := carlLocal.do("POST", "/api/v1/me/oidc/link", map[string]any{"provider": office, "password": "carls long passphrase",
		"code": carlLocal.recoveryCode()}, 200)["url"].(string)
	// The provider is asked to have the person sign in again: on a shared
	// computer, someone else's session there must not be linked silently.
	if lq, _ := url.Parse(link); lq.Query().Get("prompt") != "login" || lq.Query().Get("max_age") != "0" {
		t.Fatalf("link request without prompt=login: %s", link)
	}
	// A provider saying the sign-in was long ago is refused.
	stale := map[string]any{"sub": "o-carl", "auth_time": time.Now().Add(-time.Hour).Unix()}
	if loc := follow(carlLocal, other.Authorize(t, link, stale)); !strings.Contains(loc, "sso_error=stale") {
		t.Fatalf("link with an old sign-in: %s", loc)
	}
	link = carlLocal.do("POST", "/api/v1/me/oidc/link", map[string]any{"provider": office, "password": "carls long passphrase",
		"code": carlLocal.recoveryCode()}, 200)["url"].(string)
	fresh := map[string]any{"sub": "o-carl", "preferred_username": "carl‮gnp.exe", "auth_time": time.Now().Unix(), "groups": []string{"admins"}}
	if loc := follow(carlLocal, other.Authorize(t, link, fresh)); loc != "/account?sso=linked&sso_label=carlgnp.exe" {
		t.Fatalf("link from account (the label shown, without its bidi override): %s", loc)
	}
	// Linking keeps carl's role: groups count only for new accounts.
	if me := carlLocal.do("GET", "/api/v1/auth/me", nil, 200); me["role"] != "user" {
		t.Fatalf("carl after linking: %v", me)
	}
	// Linking an identity that belongs to someone else is refused.
	link = carlLocal.do("POST", "/api/v1/me/oidc/link", map[string]any{"provider": home, "password": "carls long passphrase",
		"code": carlLocal.recoveryCode()}, 200)["url"].(string)
	if loc := follow(carlLocal, sp.Authorize(t, link, anna)); !strings.Contains(loc, "sso_error=taken") {
		t.Fatalf("linking anna's identity to carl: %s", loc)
	}
	idList = carlLocal.do("GET", "/api/v1/me/oidc", nil, 200)["identities"].([]any)
	if len(idList) != 2 {
		t.Fatalf("carl's identities after linking: %v", idList)
	}
	ba := browser(t, base)
	ssoSignIn(ba, sp, home, "/", anna)
	for _, id := range idList { // anna cannot unlink carl's
		ba.do("DELETE", "/api/v1/me/oidc/"+id.(map[string]any)["id"].(string), nil, 404)
	}
	carlLocal.do("DELETE", "/api/v1/me/oidc/"+idList[0].(map[string]any)["id"].(string), nil, 204)
	if loc := ssoSignIn(browser(t, base), sp, home, "/", carl); loc != "/?sso=continue" {
		t.Fatalf("after unlinking: %s", loc)
	}

	// ── taking an account back unlinks its single sign-on ──
	// Someone who slipped their provider account in (a session left open,
	// a password guessed) must not keep it past a new password or a reset.
	doraID := owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "dora", "password": "doras long passphrase"}, 201)["id"].(string)
	dora := map[string]any{"sub": "u-dora", "preferred_username": "dora"}
	linkDora := func(password, code string) {
		t.Helper()
		b := browser(t, base)
		ssoSignIn(b, sp, home, "/", dora)
		b.do("POST", "/api/v1/auth/oidc/choice/link", map[string]any{"username": "dora", "password": password, "code": code}, 200)
	}
	reachesDora := func() bool {
		b := browser(t, base)
		return ssoSignIn(b, sp, home, "/", dora) == "/" && signedInAs(b) == "dora"
	}
	linkedDora := func(c *client) int { return len(c.do("GET", "/api/v1/me/oidc", nil, 200)["identities"].([]any)) }
	linkDora("doras long passphrase", "")
	if !reachesDora() {
		t.Fatal("dora's link does not sign her in")
	}
	doraLocal := signIn(t, owner, "dora", "doras long passphrase")
	doraLocal.do("POST", "/api/v1/me/password", map[string]any{"currentPassword": "doras long passphrase", "newPassword": "doras second passphrase"}, 204)
	if reachesDora() || linkedDora(doraLocal) != 0 {
		t.Fatal("the link outlived dora's new password")
	}
	linkDora("doras second passphrase", "")
	owner.do("PATCH", "/api/v1/admin/users/"+doraID, map[string]any{"password": "doras third passphrase"}, 200)
	if reachesDora() {
		t.Fatal("the link outlived an admin's password reset")
	}
	doraLocal = signIn(t, owner, "dora", "doras third passphrase")
	if linkedDora(doraLocal) != 0 {
		t.Fatal("identities left after an admin's password reset")
	}
	doraLocal.enable2FA("doras third passphrase")
	linkDora("doras third passphrase", doraLocal.recoveryCode())
	if linkedDora(doraLocal) != 1 {
		t.Fatal("dora did not link again")
	}
	owner.do("DELETE", "/api/v1/admin/users/"+doraID+"/2fa", nil, 204)
	if reachesDora() || linkedDora(doraLocal) != 0 {
		t.Fatal("the link outlived a reset of dora's second factor")
	}

	// ── groups that make admins, only where the owner allowed it ──
	bo := browser(t, base)
	ssoSignIn(bo, other, office, "/", map[string]any{"sub": "o-boss", "preferred_username": "boss", "groups": []string{"admins"}})
	if u := bo.do("POST", "/api/v1/auth/oidc/choice/create", map[string]any{"username": "boss"}, 200)["user"].(map[string]any); u["role"] != "admin" {
		t.Fatalf("boss: %v", u)
	}
	bossClaims := func(extra map[string]any) map[string]any {
		c := map[string]any{"sub": "o-boss", "preferred_username": "boss", "groups": []string{"admins"}}
		for k, v := range extra {
			c[k] = v
		}
		return c
	}

	// ── an account single sign-on made has no password ──
	if st := bo.do("GET", "/api/v1/me/oidc", nil, 200); st["hasPassword"] != false || st["confirmedUntil"] != nil {
		t.Fatalf("boss's sign-in status: %v", st)
	}
	for _, pw := range []string{"!sso", "anything at all here"} {
		browser(t, base).do("POST", "/api/v1/auth/login", map[string]any{"username": "boss", "password": pw}, 401)
	}
	// An admin from the provider's groups, without a second factor: the
	// admin pages wait for one, and nothing that needs a password works
	// before boss confirms at the provider.
	bo.do("GET", "/api/v1/admin/users", nil, 403)
	for path, body := range map[string]map[string]any{
		"/api/v1/me/2fa/setup": {},
		"/api/v1/me/password":  {"currentPassword": "", "newPassword": "boss long passphrase"},
		"/api/v1/me/oidc/link": {"provider": home},
	} {
		if e := bo.do("POST", path, body, 403); e["error"].(map[string]any)["code"] != "reauth_required" {
			t.Fatalf("%s before confirming: %v", path, e)
		}
	}
	// Only accounts without a password confirm at a provider, and only at one
	// they are linked to.
	carlLocal.do("POST", "/api/v1/me/oidc/confirm", map[string]any{"provider": office}, 409)
	bo.do("POST", "/api/v1/me/oidc/confirm", map[string]any{"provider": home}, 409)
	confirm := func() string {
		u := bo.do("POST", "/api/v1/me/oidc/confirm", map[string]any{"provider": office, "return": "/admin/users"}, 200)["url"].(string)
		if q, _ := url.Parse(u); q.Query().Get("prompt") != "login" || q.Query().Get("max_age") != "0" {
			t.Fatalf("confirmation without prompt=login: %s", u)
		}
		return u
	}
	for name, claims := range map[string]map[string]any{
		"no sign-in time":   bossClaims(nil),
		"an old sign-in":    bossClaims(map[string]any{"auth_time": time.Now().Add(-10 * time.Minute).Unix()}),
		"a future sign-in":  bossClaims(map[string]any{"auth_time": time.Now().Add(10 * time.Minute).Unix()}),
		"someone else":      {"sub": "o-stranger", "auth_time": time.Now().Unix()},
		"another provider?": bossClaims(map[string]any{"auth_time": time.Now().Unix(), "iss": sp.Issuer}),
	} {
		if loc := follow(bo, other.Authorize(t, confirm(), claims)); !strings.Contains(loc, "sso_error=") || !strings.HasPrefix(loc, "/admin/users?") {
			t.Fatalf("confirming with %s: %s", name, loc)
		}
	}
	if st := bo.do("GET", "/api/v1/me/oidc", nil, 200); st["confirmedUntil"] != nil {
		t.Fatalf("confirmed after failures: %v", st)
	}
	if loc := follow(bo, other.Authorize(t, confirm(), bossClaims(map[string]any{"auth_time": time.Now().Unix()}))); loc != "/admin/users?sso=confirmed&sso_for=confirm" {
		t.Fatalf("confirming: %s", loc)
	}
	if st := bo.do("GET", "/api/v1/me/oidc", nil, 200); st["confirmedUntil"] == nil {
		t.Fatalf("not confirmed: %v", st)
	}
	// The confirmation belongs to this session only.
	bo2 := browser(t, base)
	ssoSignIn(bo2, other, office, "/", bossClaims(nil))
	bo2.do("POST", "/api/v1/me/2fa/setup", map[string]any{}, 403)
	// A provider trusted for the second factor whose token shows none: an
	// admin who must have one here, and has none, is refused.
	owner.do("PUT", "/api/v1/admin/oidc/providers/"+office, map[string]any{"enforces2fa": true}, 200)
	if loc := ssoSignIn(browser(t, base), other, office, "/", bossClaims(nil)); !strings.Contains(loc, "sso_error=mfa") {
		t.Fatalf("boss without a second factor anywhere: %s", loc)
	}
	if b := browser(t, base); ssoSignIn(b, other, office, "/", bossClaims(map[string]any{"amr": []string{"mfa"}})) != "/" || signedInAs(b) != "boss" {
		t.Fatal("boss with the provider's second factor is not signed in")
	}
	owner.do("PUT", "/api/v1/admin/oidc/providers/"+office, map[string]any{"enforces2fa": false}, 200)
	// Now boss sets up a second factor, and the admin pages open.
	bo.enable2FA("")
	bo.do("GET", "/api/v1/admin/users", nil, 200)
	// With a second factor on, confirming is not enough to change it: the
	// code is asked for too.
	if e := bo.do("POST", "/api/v1/me/2fa/recovery", map[string]any{}, 422); e["error"].(map[string]any)["code"] != "totp_required" {
		t.Fatalf("recovery codes without a code: %v", e)
	}
	// A first password, which keeps the link.
	bo.do("POST", "/api/v1/me/password", map[string]any{"currentPassword": "", "newPassword": "boss long passphrase"}, 204)
	if st := bo.do("GET", "/api/v1/me/oidc", nil, 200); st["hasPassword"] != true || len(st["identities"].([]any)) != 1 {
		t.Fatalf("boss after setting a password: %v", st)
	}
	browser(t, base).do("POST", "/api/v1/auth/login", map[string]any{"username": "boss", "password": "boss long passphrase", "code": bo.recoveryCode()}, 200)
	// With a password, the confirmation at the provider no longer stands in for it.
	bo.do("POST", "/api/v1/me/password", map[string]any{"currentPassword": "", "newPassword": "boss other passphrase"}, 422)
	bo.do("POST", "/api/v1/me/oidc/confirm", map[string]any{"provider": office}, 409)
	bs := browser(t, base)
	ssoSignIn(bs, other, office, "/", map[string]any{"sub": "o-stranger", "groups": []string{"visitors"}})
	bs.do("POST", "/api/v1/auth/oidc/choice/create", map[string]any{"username": "stranger"}, 403)
	// The owner takes the admin rule back: the same group gives nothing more.
	owner.do("PUT", "/api/v1/admin/oidc/providers/"+office, map[string]any{"allowAdmin": false,
		"mapping": map[string]any{"rules": []map[string]any{{"group": "staff", "role": "user"}}}}, 200)
	bx := browser(t, base)
	ssoSignIn(bx, other, office, "/", map[string]any{"sub": "o-boss2", "groups": []string{"admins", "staff"}})
	if u := bx.do("POST", "/api/v1/auth/oidc/choice/create", map[string]any{"username": "boss2"}, 200)["user"].(map[string]any); u["role"] != "user" {
		t.Fatalf("boss2: %v", u)
	}

	// ── switched-off accounts, and the owner's own password ──
	users := owner.do("GET", "/api/v1/admin/users", nil, 200)["users"].([]any)
	for _, u := range users {
		if u.(map[string]any)["username"] == "anna" {
			owner.do("PATCH", "/api/v1/admin/users/"+u.(map[string]any)["id"].(string), map[string]any{"disabled": true}, 200)
		}
	}
	if loc := ssoSignIn(browser(t, base), sp, home, "/", anna); !strings.Contains(loc, "sso_error=disabled") {
		t.Fatalf("a switched-off account: %s", loc)
	}
	signIn(t, owner, "owner", "a good long phrase")

	// A provider pointed at another issuer unlinks everyone, and its secret
	// must be entered again for the new token address.
	owner.do("PUT", "/api/v1/admin/oidc/providers/"+office, map[string]any{"issuer": sp.Issuer}, 422)
	owner.do("PUT", "/api/v1/admin/oidc/providers/"+office, map[string]any{"issuer": sp.Issuer, "clientSecret": "x"}, 200)
	if ids := carlLocal.do("GET", "/api/v1/me/oidc", nil, 200)["identities"].([]any); len(ids) != 0 {
		t.Fatalf("identities kept across an issuer change: %v", ids)
	}

	// Nothing secret reached the activity log.
	var actList []any
	getJSON(t, owner, "/api/v1/admin/activity?limit=1000", &actList)
	acts := jsonText(actList)
	for _, secret := range []string{sp.ClientSecret, other.ClientSecret, "code=", "id_token", "eyJ"} {
		if strings.Contains(acts, secret) {
			t.Fatalf("activity log holds %q", secret)
		}
	}
	mustContain(t, "activity", acts, "auth.sso_failed")
	mustContain(t, "activity", acts, "auth.sso_linked")
	mustContain(t, "activity", acts, "signed in with Home")
	mustContain(t, "activity", acts, "auth.sso_confirmed")
	mustContain(t, "activity", acts, "Single sign-on unlinked from dora (1): the password was changed")
	mustContain(t, "activity", acts, "Single sign-on unlinked from dora (1): an admin set a new password")
	mustContain(t, "activity", acts, "Single sign-on unlinked from dora (1): two-factor sign-in was reset")
	// Answers anyone could forge (a wrong or missing state) are only logged
	// by the server, never as activity.
	if strings.Contains(acts, "started in this browser") || strings.Contains(acts, "already used") {
		t.Fatal("a forged answer reached the activity log")
	}
}
