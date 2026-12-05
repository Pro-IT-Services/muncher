package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"muncher/internal/auth"
)

// inviteEnv is a set-up server for the invite tests, with direct access to
// its database (to make an invite expire, and to look for codes in it).
type inviteEnv struct {
	t       *testing.T
	owner   *client
	dataDir string
	pg      *pgx.ConnConfig // the server's PostgreSQL database; nil for SQLite
}

// setUpDatabase runs a fresh server on database through setup and signs the
// owner in, with two-factor sign-in.
func setUpDatabase(t *testing.T, database map[string]any) (*client, string, func()) {
	t.Helper()
	t.Setenv("MUNCHER_DB_DRIVER", "")
	dataDir := t.TempDir()
	c, stop := start(t, dataDir)
	c.do("POST", "/api/v1/setup/complete", map[string]any{
		"token": setupToken, "database": database,
		"owner": map[string]any{"username": "owner", "password": "a good long phrase"},
	}, 200)
	c.do("POST", "/api/v1/auth/login", map[string]any{"username": "owner", "password": "a good long phrase", "useCookie": true}, 200)
	c.enable2FA("a good long phrase")
	return c, dataDir, stop
}

// newInviteEnv starts a server on SQLite, or on a new PostgreSQL database
// (skipped without MUNCHER_TEST_PG_DSN).
func newInviteEnv(t *testing.T, postgres bool) (*inviteEnv, func()) {
	t.Helper()
	if !postgres {
		c, dir, stop := setUpDatabase(t, map[string]any{"driver": "sqlite"})
		return &inviteEnv{t: t, owner: c, dataDir: dir}, stop
	}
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
	name := "muncher_inv_" + hex.EncodeToString(b)
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		conn.Close(ctx)
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		conn.Close(ctx)
	})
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
	c, dir, stop := setUpDatabase(t, map[string]any{"driver": "postgres", "postgres": pg})
	own := cc.Copy()
	own.Database = name
	return &inviteEnv{t: t, owner: c, dataDir: dir, pg: own}, stop
}

// pgConn connects to the server's PostgreSQL database.
func (e *inviteEnv) pgConn() *pgx.Conn {
	e.t.Helper()
	conn, err := pgx.ConnectConfig(context.Background(), e.pg.Copy())
	if err != nil {
		e.t.Fatal(err)
	}
	return conn
}

// exec runs a statement on the server's database behind its back.
func (e *inviteEnv) exec(query string) {
	e.t.Helper()
	if e.pg != nil {
		conn := e.pgConn()
		defer conn.Close(context.Background())
		if _, err := conn.Exec(context.Background(), query); err != nil {
			e.t.Fatal(err)
		}
		return
	}
	d, err := sql.Open("sqlite", filepath.Join(e.dataDir, "muncher.db")+"?_pragma=busy_timeout(10000)")
	if err != nil {
		e.t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exec(query); err != nil {
		e.t.Fatal(err)
	}
}

// stored is everything the database holds that could carry a code: for
// SQLite the database files themselves, for PostgreSQL every row of every
// table as text.
func (e *inviteEnv) stored() []byte {
	e.t.Helper()
	var out []byte
	if e.pg != nil {
		conn := e.pgConn()
		defer conn.Close(context.Background())
		rows, err := conn.Query(context.Background(),
			"SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE'")
		if err != nil {
			e.t.Fatal(err)
		}
		tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			e.t.Fatal(err)
		}
		for _, tb := range tables {
			var all string
			err := conn.QueryRow(context.Background(), "SELECT COALESCE(string_agg(row_to_json(t)::text, ' '), '') FROM "+
				pgx.Identifier{tb}.Sanitize()+" t").Scan(&all)
			if err != nil {
				e.t.Fatal(err)
			}
			out = append(out, all...)
		}
		return out
	}
	for _, f := range []string{"muncher.db", "muncher.db-wal"} {
		b, err := os.ReadFile(filepath.Join(e.dataDir, f))
		if err != nil && !os.IsNotExist(err) {
			e.t.Fatal(err)
		}
		out = append(out, b...)
	}
	return out
}

// guest is a browser of someone without an account.
func (e *inviteEnv) guest() *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: e.t, base: e.owner.base, http: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
}

func errCode(m map[string]any) string {
	e, _ := m["error"].(map[string]any)
	s, _ := e["code"].(string)
	return s
}

func lookup(c *client, code string, want int) map[string]any {
	c.t.Helper()
	return c.do("POST", "/api/v1/invites/lookup", map[string]any{"code": code}, want)
}

func accept(c *client, code, name, password, language string, want int) map[string]any {
	c.t.Helper()
	return c.do("POST", "/api/v1/invites/accept", map[string]any{"code": code, "username": name, "password": password,
		"language": language, "useCookie": true, "device": map[string]any{"id": "browser-" + name, "name": "Browser"}}, want)
}

func makeInvite(c *client, body map[string]any) (code, id string) {
	c.t.Helper()
	out := c.do("POST", "/api/v1/admin/invites", body, 201)
	return out["code"].(string), out["invite"].(map[string]any)["id"].(string)
}

func randomCode() string {
	b := make([]byte, 18)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

type inviteListJSON struct {
	Invites []struct {
		ID        string `json:"id"`
		Note      string `json:"note"`
		Role      string `json:"role"`
		Uses      int    `json:"uses"`
		MaxUses   int    `json:"maxUses"`
		State     string `json:"state"`
		CreatedBy struct {
			Username string `json:"username"`
		} `json:"createdBy"`
		Joined []struct {
			Username string `json:"username"`
		} `json:"joined"`
	} `json:"invites"`
}

func activityKinds(t *testing.T, c *client) map[string]int {
	t.Helper()
	var list []struct {
		Kind string `json:"kind"`
	}
	getJSON(t, c, "/api/v1/admin/activity?limit=1000", &list)
	out := map[string]int{}
	for _, a := range list {
		out[a.Kind]++
	}
	return out
}

func TestInvitesSQLite(t *testing.T)   { runInviteTests(t, false) }
func TestInvitesPostgres(t *testing.T) { runInviteTests(t, true) }

func runInviteTests(t *testing.T, postgres bool) {
	t.Run("Flow", func(t *testing.T) {
		e, stop := newInviteEnv(t, postgres)
		defer stop()
		runInviteFlow(t, e)
	})
	t.Run("RaceAndRateLimit", func(t *testing.T) {
		e, stop := newInviteEnv(t, postgres)
		defer stop()
		runInviteRace(t, e)
	})
}

// runInviteFlow makes, uses, lists, expires and withdraws invites, and tries
// to get more out of them than their maker may give. It stays under the
// invite page's lockout (ten failures per address).
func runInviteFlow(t *testing.T, e *inviteEnv) {
	owner := e.owner
	media := t.TempDir()
	for _, d := range []string{"Kids", "Films"} {
		if err := os.MkdirAll(filepath.Join(media, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	kids := owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Kids", "kind": "movie", "paths": []string{filepath.Join(media, "Kids")}}, 201)["id"].(string)
	owner.do("POST", "/api/v1/admin/libraries", map[string]any{"name": "Films", "kind": "movie", "paths": []string{filepath.Join(media, "Films")}}, 201)
	admID := owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "adm", "password": "admins long passphrase", "role": "admin"}, 201)["id"].(string)
	adm := signIn(t, owner, "adm", "admins long passphrase")
	adm.enable2FA("admins long passphrase")
	var codes []string

	// An admin cannot invite admins, nor make nonsense.
	if e := adm.do("POST", "/api/v1/admin/invites", map[string]any{"role": "admin"}, 403); errCode(e) != "forbidden" {
		t.Fatalf("admin invite by an admin: %v", e)
	}
	adm.do("POST", "/api/v1/admin/invites", map[string]any{"role": "owner"}, 422)
	adm.do("POST", "/api/v1/admin/invites", map[string]any{"maxUses": 0}, 422)
	adm.do("POST", "/api/v1/admin/invites", map[string]any{"expiresInHours": 24 * 365}, 422)
	adm.do("POST", "/api/v1/admin/invites", map[string]any{"allLibraries": false, "libraryIds": []string{"nope"}}, 422)
	adm.do("POST", "/api/v1/admin/invites", map[string]any{"maxAge": 30}, 422)
	// Not an admin: no invites at all.
	owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "plain", "password": "plain long passphrase"}, 201)
	plain := signIn(t, owner, "plain", "plain long passphrase")
	plain.do("POST", "/api/v1/admin/invites", map[string]any{}, 403)
	plain.do("GET", "/api/v1/admin/invites", nil, 403)

	// A child's invite: one library, an age limit, downloads and requests
	// (which children do not get by default).
	made := adm.do("POST", "/api/v1/admin/invites", map[string]any{"role": "child", "allLibraries": false,
		"libraryIds": []string{kids}, "maxAge": 7, "canDownload": true, "canRequest": true, "note": "for Sam"}, 201)
	code := made["code"].(string)
	codes = append(codes, code)
	inv := made["invite"].(map[string]any)
	exp, _ := time.Parse(time.RFC3339, inv["expiresAt"].(string))
	if made["path"] != "/invite#"+code || made["url"] != owner.base+"/invite#"+code || len(code) != 24 || inv["maxUses"] != 1.0 || inv["state"] != "active" ||
		exp.Sub(time.Now()) < 6*24*time.Hour || exp.Sub(time.Now()) > 7*24*time.Hour+time.Minute {
		t.Fatalf("made: %v", made)
	}
	if _, leaked := inv["code"]; leaked {
		t.Fatal("the invite itself carries the code")
	}

	guest := e.guest()
	// The page learns that the code works and whether two-factor sign-in
	// comes with it; nothing else.
	if look := lookup(guest, code, 200); look["usable"] != true || look["requireTwoFactor"] != false || len(look) != 2 {
		t.Fatalf("lookup: %v", look)
	}
	if e := lookup(guest, "not a code", 404); errCode(e) != "invite_invalid" { // failure 1
		t.Fatalf("malformed code: %v", e)
	}
	unknown := lookup(guest, randomCode(), 404) // failure 2
	// A cross-site page cannot use the browser to sign up.
	req, _ := http.NewRequest("POST", guest.base+"/api/v1/invites/accept", strings.NewReader(`{"code":"`+code+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example")
	if resp, err := guest.http.Do(req); err != nil || resp.StatusCode != 403 {
		t.Fatalf("cross-site accept: %v %v", resp, err)
	} else {
		resp.Body.Close()
	}
	// The rules for names, passwords and languages apply.
	accept(guest, code, "sam", "short", "", 422)
	accept(guest, code, "bad name!", "sams long passphrase", "", 422)
	accept(guest, code, "sam", "sams long passphrase", "klingon", 422)
	// A taken name is said to be taken (the guest must choose another) and
	// does not use the invite up.
	if e := accept(guest, code, "ADM", "sams long passphrase", "", 409); errCode(e) != "username_taken" { // failure 3
		t.Fatalf("taken name: %v", e)
	}
	out := accept(guest, code, "sam", "sams long passphrase", "de", 201)
	if _, leaked := out["token"]; leaked {
		t.Fatal("a cookie sign-up returned the token")
	}
	me := guest.do("GET", "/api/v1/auth/me", nil, 200)
	if me["username"] != "sam" || me["role"] != "child" || me["language"] != "de" || me["mustSetUpTwoFactor"] != nil {
		t.Fatalf("new account: %v", me)
	}
	samID := me["id"].(string)
	var libs []map[string]any
	getJSON(t, guest, "/api/v1/libraries", &libs)
	if len(libs) != 1 || libs[0]["id"] != kids {
		t.Fatalf("sam's libraries: %v", libs)
	}
	if d := guest.do("GET", "/api/v1/me/downloads", nil, 200); d["files"] != true {
		t.Fatalf("sam's download rights: %v", d)
	}
	if l := guest.do("GET", "/api/v1/me/request-limits", nil, 200); l["canRequest"] != true {
		t.Fatalf("sam's request rights: %v", l)
	}
	if u := owner.do("GET", "/api/v1/admin/users/"+samID+"/rights", nil, 200); u["canDownload"] != true || u["requireTwoFactor"] != false {
		t.Fatalf("sam's rights: %v", u)
	}

	// Used once: now it fails like any other code.
	other := e.guest()
	if e1, e2 := lookup(other, code, 404), unknown; errCode(e1) != errCode(e2) || e1["error"].(map[string]any)["message"] != e2["error"].(map[string]any)["message"] { // failure 4
		t.Fatalf("used up %v, unknown %v", e1, e2)
	}
	accept(other, code, "sam2", "sams long passphrase", "", 404) // failure 5

	// The admins see who joined.
	var list inviteListJSON
	getJSON(t, adm, "/api/v1/admin/invites", &list)
	if len(list.Invites) != 1 || list.Invites[0].Uses != 1 || list.Invites[0].State != "used" ||
		len(list.Invites[0].Joined) != 1 || list.Invites[0].Joined[0].Username != "sam" || list.Invites[0].CreatedBy.Username != "adm" {
		t.Fatalf("list: %+v", list)
	}

	// Expiry.
	expCode, _ := makeInvite(adm, map[string]any{"note": "expiring", "expiresInHours": 1})
	codes = append(codes, expCode)
	lookup(other, expCode, 200)
	e.exec("UPDATE invites SET expires_at = 1 WHERE note = 'expiring'")
	lookup(other, expCode, 404) // failure 6

	// Withdrawal, also twice.
	rvCode, rvID := makeInvite(adm, map[string]any{"maxUses": 5})
	codes = append(codes, rvCode)
	adm.do("POST", "/api/v1/admin/invites/"+rvID+"/revoke", nil, 204)
	adm.do("POST", "/api/v1/admin/invites/"+rvID+"/revoke", nil, 204)
	adm.do("POST", "/api/v1/admin/invites/nope/revoke", nil, 404)
	accept(other, rvCode, "rita", "ritas long passphrase", "", 404) // failure 7

	// The owner's admin invite: admins cannot withdraw it, and it makes an
	// admin (limits do not apply to admins).
	boss, bossID := makeInvite(owner, map[string]any{"role": "admin", "maxAge": 7, "canDownload": false})
	codes = append(codes, boss)
	adm.do("POST", "/api/v1/admin/invites/"+bossID+"/revoke", nil, 403)
	b := e.guest()
	if out := accept(b, boss, "boss", "bosses long passphrase", "", 201); out["user"].(map[string]any)["role"] != "admin" {
		t.Fatalf("admin invite: %v", out)
	}

	// What an invite gives is checked against its maker again when it is
	// used: a demoted admin's invites stop working ...
	pending, _ := makeInvite(adm, map[string]any{"maxUses": 3})
	codes = append(codes, pending)
	owner.do("PATCH", "/api/v1/admin/users/"+admID, map[string]any{"role": "user"}, 200)
	lookup(other, pending, 404)
	accept(other, pending, "nina", "ninas long passphrase", "", 404)
	if k := activityKinds(t, owner); k["invite.refused"] == 0 {
		t.Fatalf("refused invite not in the activity log: %v", k)
	}
	// ... and work again when they are an admin again ...
	owner.do("PATCH", "/api/v1/admin/users/"+admID, map[string]any{"role": "admin"}, 200)
	lookup(other, pending, 200)
	// ... but not while they are disabled.
	owner.do("PATCH", "/api/v1/admin/users/"+admID, map[string]any{"disabled": true}, 200)
	accept(other, pending, "nina", "ninas long passphrase", "", 404)
	owner.do("PATCH", "/api/v1/admin/users/"+admID, map[string]any{"disabled": false}, 200)
	accept(other, pending, "nina", "ninas long passphrase", "", 201)
	if me := other.do("GET", "/api/v1/auth/me", nil, 200); me["role"] != "user" {
		t.Fatalf("nina: %v", me)
	}

	// An invite that asks for two-factor sign-in: the new account can do
	// nothing else until it is on.
	tf, _ := makeInvite(owner, map[string]any{"requireTwoFactor": true})
	codes = append(codes, tf)
	tess := e.guest()
	if look := lookup(tess, tf, 200); look["requireTwoFactor"] != true {
		t.Fatalf("lookup of a two-factor invite: %v", look)
	}
	accept(tess, tf, "tess", "tess long passphrase", "", 201)
	if me := tess.do("GET", "/api/v1/auth/me", nil, 200); me["mustSetUpTwoFactor"] != true {
		t.Fatalf("tess before two-factor sign-in: %v", me)
	}
	if e := tess.do("GET", "/api/v1/libraries", nil, 403); errCode(e) != "2fa_setup_required" {
		t.Fatalf("tess's libraries before two-factor sign-in: %v", e)
	}
	tess.do("GET", "/api/v1/home", nil, 403)
	tess.enable2FA("tess long passphrase")
	tess.do("GET", "/api/v1/libraries", nil, 200)
	if me := tess.do("GET", "/api/v1/auth/me", nil, 200); me["mustSetUpTwoFactor"] != nil {
		t.Fatalf("tess after two-factor sign-in: %v", me)
	}

	// Per-person rights can be changed afterwards (admins manage users).
	// (Disabling signed adm out.)
	adm2 := e.guest()
	adm2.do("POST", "/api/v1/auth/login", map[string]any{"username": "adm", "password": "admins long passphrase",
		"code": nextCode(adm.totp), "useCookie": true}, 200)
	adm2.do("PUT", "/api/v1/admin/users/"+samID+"/rights", map[string]any{"canDownload": false, "requireTwoFactor": false}, 200)
	if d := guest.do("GET", "/api/v1/me/downloads", nil, 200); d["files"] != false {
		t.Fatalf("sam's download rights after the change: %v", d)
	}

	k := activityKinds(t, owner)
	if k["invite.created"] != 6 || k["invite.used"] != 4 || k["invite.revoked"] != 1 {
		t.Fatalf("activity: %v", k)
	}
	// No code is kept anywhere: not in the invites, not in the activity log.
	stored := e.stored()
	for _, c := range codes {
		if bytes.Contains(stored, []byte(c)) {
			t.Fatalf("code %s found in the database", c)
		}
	}
	// (The search does see the invites: their hashes are there.)
	if !bytes.Contains(stored, []byte(auth.HashInviteCode(codes[0]))) {
		t.Fatal("the invites' hashes are not where the codes were looked for")
	}

	// The clean-up task removes invites that stopped working over 90 days
	// ago: the expired one, and Sam's once its use is that old. The rest
	// (withdrawn or used up lately, or still usable) stay.
	getJSON(t, owner, "/api/v1/admin/invites", &list)
	before := len(list.Invites)
	e.exec("UPDATE invite_uses SET used_at = 1 WHERE user_id = '" + samID + "'")
	e.exec("UPDATE invites SET created_at = 1 WHERE note = 'for Sam'")
	owner.do("POST", "/api/v1/admin/tasks/invites.cleanup/run", map[string]any{}, 202)
	waitIdle(t, owner)
	getJSON(t, owner, "/api/v1/admin/invites", &list)
	if len(list.Invites) != before-2 {
		t.Fatalf("after the clean-up: %d of %d invites left: %+v", len(list.Invites), before, list)
	}
	for _, i := range list.Invites {
		if i.Note == "for Sam" || i.Note == "expiring" {
			t.Fatalf("not cleaned up: %+v", i)
		}
	}
	if k := activityKinds(t, owner); k["invite.used"] != 4 {
		t.Fatalf("activity after the clean-up: %v", k)
	}
}

// runInviteRace uses a one-use invite from many browsers at once (one
// account is made), then runs into the invite page's lockout.
func runInviteRace(t *testing.T, e *inviteEnv) {
	code, _ := makeInvite(e.owner, map[string]any{})
	const n = 8
	statuses := make([]int, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for k := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			g := e.guest()
			body, _ := json.Marshal(map[string]any{"code": code, "username": "racer" + string(rune('a'+k)),
				"password": "a racing long passphrase", "useCookie": true})
			req, _ := http.NewRequest("POST", g.base+"/api/v1/invites/accept", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			<-start
			resp, err := g.http.Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
			statuses[k] = resp.StatusCode
		}()
	}
	close(start)
	wg.Wait()
	made := 0
	for _, s := range statuses {
		switch s {
		case 201:
			made++
		case 404:
		default:
			t.Errorf("status %d", s)
		}
	}
	if made != 1 {
		t.Fatalf("%d accounts from a one-use invite: %v", made, statuses)
	}
	var list inviteListJSON
	getJSON(t, e.owner, "/api/v1/admin/invites", &list)
	if list.Invites[0].Uses != 1 || len(list.Invites[0].Joined) != 1 {
		t.Fatalf("after the race: %+v", list)
	}

	// Seven failures so far; three more lock this address out, also for a
	// code that works.
	good, _ := makeInvite(e.owner, map[string]any{})
	g := e.guest()
	for range 3 {
		lookup(g, randomCode(), 404)
	}
	if e := lookup(g, good, 429); errCode(e) != "rate_limited" {
		t.Fatalf("after ten failures: %v", e)
	}
	accept(g, good, "late", "a late long passphrase", "", 429)
	// Signing in is not affected.
	signIn(t, e.owner, "racer"+string(rune('a'+indexOf(statuses, 201))), "a racing long passphrase")
}

// TestTwoFactorRequiredLater: when an admin asks for two-factor sign-in of
// someone already signed in, what they had open stops (the event stream
// within a keep-alive, the Jellyfin token) except signing out.
func TestTwoFactorRequiredLater(t *testing.T) {
	t.Setenv("MUNCHER_JELLYFIN_LISTEN", "127.0.0.1:0")
	owner, _, stop := setUp(t)
	defer stop()
	st := owner.do("GET", "/api/v1/admin/settings/jellyfin", nil, 200)
	if st["running"] != true {
		t.Fatalf("jellyfin port not running: %v", st)
	}
	carlID := owner.do("POST", "/api/v1/admin/users", map[string]any{"username": "carl", "password": "carls long passphrase"}, 201)["id"].(string)
	carl := signIn(t, owner, "carl", "carls long passphrase")
	events, closeEvents := openEvents(t, carl)
	defer closeEvents()
	waitEvent(t, events, func(e sseEvent) bool { return e.Type == "hello" })
	app := &jfClient{t: t, base: "http://" + st["address"].(string), app: "Findroid", device: "Phone", deviceID: "c1"}
	app.token = app.do("POST", "/Users/AuthenticateByName", map[string]any{"Username": "carl", "Pw": "carls long passphrase"}, 200)["AccessToken"].(string)
	app.do("GET", "/Users/Me", nil, 200)

	// An e-reader with an app password, over OPDS and KOReader sync.
	appPw := carl.do("POST", "/api/v1/me/app-passwords", map[string]any{"name": "Kobo", "password": "carls long passphrase"}, 201)["password"].(string)
	opds := &reader{t: t, base: owner.base, user: "carl", pass: appPw}
	kosync := &reader{t: t, base: owner.base, hdr: map[string]string{"x-auth-user": "carl", "x-auth-key": md5Hex(appPw)}}
	if resp, body := opds.get("GET", "/opds/", nil); resp.StatusCode != 200 {
		t.Fatalf("opds before: %d %s", resp.StatusCode, body)
	}
	if resp, body := kosync.get("GET", "/kosync/users/auth", nil); resp.StatusCode != 200 {
		t.Fatalf("kosync before: %d %s", resp.StatusCode, body)
	}

	owner.do("PUT", "/api/v1/admin/users/"+carlID+"/rights", map[string]any{"requireTwoFactor": true}, 200)
	if e := carl.do("GET", "/api/v1/libraries", nil, 403); errCode(e) != "2fa_setup_required" {
		t.Fatalf("carl's libraries: %v", e)
	}
	// The e-reader is held back too, and the account's single sign-on
	// status stays readable (an account without a password confirms the
	// setup at its provider).
	if resp, body := opds.get("GET", "/opds/", nil); resp.StatusCode != 403 {
		t.Fatalf("opds after: %d %s", resp.StatusCode, body)
	}
	if resp, body := kosync.get("GET", "/kosync/users/auth", nil); resp.StatusCode != 403 {
		t.Fatalf("kosync after: %d %s", resp.StatusCode, body)
	}
	carl.do("GET", "/api/v1/me/oidc", nil, 200)
	app.do("GET", "/Users/Me", nil, 403)
	// Giving up the Jellyfin token still works.
	app.do("POST", "/Sessions/Logout", nil, 204)
	app.do("GET", "/Users/Me", nil, 401)

	// With a public address set, invite links are built on it, not on the
	// address the request came to.
	owner.do("PUT", "/api/v1/admin/settings/public-url", map[string]any{"publicUrl": "https://media.example.com"}, 200)
	if made := owner.do("POST", "/api/v1/admin/invites", map[string]any{}, 201); made["url"] != "https://media.example.com/invite#"+made["code"].(string) {
		t.Fatalf("invite on the public address: %v", made)
	}
	owner.do("PUT", "/api/v1/admin/settings/public-url", map[string]any{"publicUrl": ""}, 200)

	// The open event stream ends at its next keep-alive (25 s).
	deadline := time.After(40 * time.Second)
	for done := false; !done; {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatal("event stream closed without signed_out")
			}
			done = ev.Type == "signed_out"
		case <-deadline:
			t.Fatal("event stream still open after two-factor sign-in became required")
		}
	}
}

func indexOf(list []int, v int) int {
	for i, x := range list {
		if x == v {
			return i
		}
	}
	return -1
}
