package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"muncher/internal/auth"
	"muncher/internal/config"
)

const setupToken = "test-token-1234"

type client struct {
	t    *testing.T
	base string
	http *http.Client
	// remote makes requests look relayed from the internet (a forwarded
	// header), so the setup token is required as for a stranger.
	remote bool
	// totp is the signed-in person's two-factor secret, once set up, and
	// recovery the unused recovery codes.
	totp     string
	recovery []string
}

// enable2FA turns on two-factor sign-in for the signed-in person, as the
// admin pages demand of administrators.
func (c *client) enable2FA(password string) {
	c.t.Helper()
	st := c.do("POST", "/api/v1/me/2fa/setup", map[string]any{"password": password}, 200)
	c.totp, _ = st["secret"].(string)
	out := c.do("POST", "/api/v1/me/2fa/enable", map[string]any{"code": auth.TOTPCode(c.totp, time.Now())}, 200)
	for _, r := range out["recoveryCodes"].([]any) {
		c.recovery = append(c.recovery, r.(string))
	}
}

// recoveryCode hands out an unused recovery code.
func (c *client) recoveryCode() string {
	c.t.Helper()
	if len(c.recovery) == 0 {
		c.t.Fatal("no recovery codes left")
	}
	r := c.recovery[0]
	c.recovery = c.recovery[1:]
	return r
}

// nextCode is a code not used yet (the one after the current time step).
func nextCode(secret string) string {
	return auth.TOTPCode(secret, time.Now().Add(30*time.Second))
}

func (c *client) do(method, path string, body any, wantStatus int) map[string]any {
	c.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.remote {
		req.Header.Set("X-Forwarded-For", "203.0.113.9")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		c.t.Fatalf("%s %s: status %d, want %d; body %s", method, path, resp.StatusCode, wantStatus, raw)
	}
	out := map[string]any{}
	if len(raw) > 0 && raw[0] == '{' {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

// start runs the server on a random port and returns a client for it.
func start(t *testing.T, dataDir string) (*client, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan string, 1)
	done := make(chan error, 1)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		done <- Run(ctx, Options{DataDir: dataDir, Listen: "127.0.0.1:0", Log: log, Ready: ready, SetupToken: setupToken})
	}()
	var addr string
	select {
	case addr = <-ready:
	case err := <-done:
		cancel()
		t.Fatalf("server failed to start: %v", err)
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatal("server did not start")
	}
	jar, _ := cookiejar.New(nil)
	c := &client{t: t, base: "http://" + addr, http: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
	return c, func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("server exit: %v", err)
		}
	}
}

func runSetupFlow(t *testing.T, database map[string]any) {
	t.Setenv("MUNCHER_DB_DRIVER", "")
	dataDir := t.TempDir()
	c, stop := start(t, dataDir)

	info := c.do("GET", "/api/v1/system/info", nil, 200)
	if info["mode"] != "setup" {
		t.Fatalf("fresh server mode = %v", info["mode"])
	}
	if _, ok := info["builtInKeys"].(map[string]any); !ok {
		t.Fatalf("setup info does not say which built-in keys exist: %v", info)
	}
	c.do("GET", "/api/v1/auth/me", nil, 503)
	// From this computer no setup token is needed ...
	if info["needsToken"] != false {
		t.Fatalf("a local browser is asked for the setup token: %v", info)
	}
	c.do("POST", "/api/v1/setup/token", map[string]any{"token": "wrong"}, 204)
	// ... but through a proxy (possibly from the internet) it is.
	c.remote = true
	defer func() { c.remote = false }()
	if c.do("GET", "/api/v1/system/info", nil, 200)["needsToken"] != true {
		t.Fatal("a proxied caller is not asked for the setup token")
	}
	c.do("POST", "/api/v1/setup/token", map[string]any{"token": "wrong"}, 403)
	c.do("POST", "/api/v1/setup/token", map[string]any{"token": setupToken}, 204)

	test := c.do("POST", "/api/v1/setup/database/test", map[string]any{"token": setupToken, "database": database}, 200)
	if test["ok"] != true {
		t.Fatalf("database test failed: %v", test)
	}

	owner := map[string]any{"username": "Marko", "password": "short"}
	c.do("POST", "/api/v1/setup/complete", map[string]any{"token": setupToken, "database": database, "owner": owner}, 422)
	owner["password"] = "a good long phrase"
	// The metadata step: a bad language is refused before anything is set up.
	meta := map[string]any{"language": "Slovak", "country": "SK", "useBuiltIn": false}
	c.do("POST", "/api/v1/setup/metadata/check", map[string]any{"token": setupToken, "metadata": meta}, 422)
	c.do("POST", "/api/v1/setup/metadata/check", map[string]any{"token": "wrong", "metadata": meta}, 403)
	c.do("POST", "/api/v1/setup/complete", map[string]any{"token": setupToken, "database": database, "owner": owner, "metadata": meta}, 422)
	meta["language"] = "sk-SK"
	c.do("POST", "/api/v1/setup/metadata/check", map[string]any{"token": setupToken, "metadata": meta}, 204)
	c.do("POST", "/api/v1/setup/complete", map[string]any{"token": setupToken, "database": database, "owner": owner, "metadata": meta}, 200)

	// The same process switches to normal mode without a restart.
	if c.do("GET", "/api/v1/system/info", nil, 200)["mode"] != "normal" {
		t.Fatal("server did not switch to normal mode")
	}
	c.do("POST", "/api/v1/setup/complete", map[string]any{"token": setupToken, "owner": owner}, 409)
	c.do("GET", "/api/v1/auth/me", nil, 401)
	c.do("POST", "/api/v1/auth/login", map[string]any{"username": "marko", "password": "wrong password!"}, 401)

	login := c.do("POST", "/api/v1/auth/login", map[string]any{
		"username": "marko", "password": "a good long phrase", "useCookie": true,
		"device": map[string]any{"id": "test-device", "name": "Test", "client": "go test"},
	}, 200)
	if _, leaked := login["token"]; leaked {
		t.Fatal("cookie login must not return the token in the body")
	}
	me := c.do("GET", "/api/v1/auth/me", nil, 200)
	if me["username"] != "Marko" || me["role"] != "owner" {
		t.Fatalf("me = %v", me)
	}
	// The admin pages wait for two-factor sign-in.
	if e := c.do("GET", "/api/v1/admin/activity", nil, 403); e["error"].(map[string]any)["code"] != "2fa_required" {
		t.Fatalf("admin pages without two-factor sign-in: %v", e)
	}
	if st := c.do("GET", "/api/v1/me/2fa", nil, 200); st["required"] != true || st["enabled"] != false || st["available"] != true {
		t.Fatalf("2fa status before setup: %v", st)
	}
	c.do("POST", "/api/v1/me/2fa/setup", map[string]any{"password": "wrong password!"}, 422)
	c.enable2FA("a good long phrase")
	if st := c.do("GET", "/api/v1/me/2fa", nil, 200); st["enabled"] != true || st["recoveryCodesLeft"] != float64(10) {
		t.Fatalf("2fa status after setup: %v", st)
	}
	// Replacing a working setup needs its code, not just the password.
	c.do("POST", "/api/v1/me/2fa/setup", map[string]any{"password": "a good long phrase"}, 422)
	c.do("GET", "/api/v1/admin/activity", nil, 200)
	// Only the owner may lift the requirement, and the owner may.
	c.do("PUT", "/api/v1/admin/settings/features", map[string]any{"adminTwoFactor": false}, 200)
	c.do("PUT", "/api/v1/admin/settings/features", map[string]any{"adminTwoFactor": true}, 200)
	secret := c.totp
	// The wizard's metadata choice was kept.
	ms := c.do("GET", "/api/v1/admin/settings/metadata", nil, 200)
	if ms["language"] != "sk-SK" || ms["country"] != "SK" || ms["useBuiltIn"] != false {
		t.Fatalf("metadata settings after setup = %v", ms)
	}
	c.do("GET", "/", nil, 200) // web interface (placeholder or built)
	c.do("POST", "/api/v1/auth/logout", nil, 204)
	c.do("GET", "/api/v1/auth/me", nil, 401)
	stop()

	if _, err := os.Stat(dataDir + "/" + config.FileName); err != nil {
		t.Fatalf("bootstrap file not written: %v", err)
	}

	// After a restart the server comes up in normal mode, data intact.
	c, stop = start(t, dataDir)
	defer stop()
	if c.do("GET", "/api/v1/system/info", nil, 200)["mode"] != "normal" {
		t.Fatal("restarted server is not in normal mode")
	}
	// Now the password alone is not enough, nor a made-up code.
	if e := c.do("POST", "/api/v1/auth/login", map[string]any{"username": "Marko", "password": "a good long phrase"}, 401); e["error"].(map[string]any)["code"] != "totp_required" {
		t.Fatalf("login without the second factor: %v", e)
	}
	c.do("POST", "/api/v1/auth/login", map[string]any{"username": "Marko", "password": "a good long phrase", "code": "000000"}, 401)
	tok := c.do("POST", "/api/v1/auth/login", map[string]any{"username": "Marko", "password": "a good long phrase", "code": nextCode(secret)}, 200)
	raw, _ := tok["token"].(string)
	req, _ := http.NewRequest("GET", c.base+"/api/v1/me/devices", nil)
	req.Header.Set("Authorization", "Bearer "+raw)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("bearer request failed: %v %v", err, resp)
	}
	resp.Body.Close()
}

func TestSetupFlowSQLite(t *testing.T) {
	runSetupFlow(t, map[string]any{"driver": "sqlite"})
}

func TestSetupFlowPostgres(t *testing.T) {
	admin := os.Getenv("MUNCHER_TEST_PG_DSN")
	if admin == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("MUNCHER_TEST_PG_DSN must be set in CI")
		}
		t.Skip("MUNCHER_TEST_PG_DSN not set")
	}
	ctx := context.Background()
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	name := "muncher_app_" + hex.EncodeToString(b)
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")

	cfg, err := pgxpool.ParseConfig(admin)
	if err != nil {
		t.Fatal(err)
	}
	cc := cfg.ConnConfig
	pg := map[string]any{"host": cc.Host, "port": int(cc.Port), "database": name, "user": cc.User}
	if cc.Password != "" {
		pg["password"] = cc.Password
	}
	if cc.TLSConfig == nil {
		pg["sslmode"] = "disable"
	}
	runSetupFlow(t, map[string]any{"driver": "postgres", "postgres": pg})
}
