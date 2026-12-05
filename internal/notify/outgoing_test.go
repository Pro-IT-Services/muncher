package notify

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite"
	"muncher/internal/domain"
	"muncher/internal/events"
	"muncher/internal/jobs"
	"muncher/internal/secrets"
)

// ── test setup ───────────────────────────────────────────────────────────

type env struct {
	t      *testing.T
	store  db.Store
	svc    *Service
	runner *jobs.Runner
	bus    *events.Bus
	ctx    context.Context
}

func newEnv(t *testing.T) *env {
	t.Helper()
	store, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	box, err := secrets.New([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	bus := events.New()
	runner := jobs.NewRunner(store, bus, log)
	svc := &Service{Store: store, Bus: bus, Log: log, Box: box, Runner: runner}
	svc.Register(runner)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return &env{t: t, store: store, svc: svc, runner: runner, bus: bus, ctx: ctx}
}

// start runs the job runner.
func (e *env) start() {
	e.t.Helper()
	if err := e.runner.Start(e.ctx); err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { e.runner.Stop(time.Second) })
}

func (e *env) user(name string, role domain.Role, allLibraries bool) *domain.User {
	e.t.Helper()
	u := &domain.User{ID: db.NewID(), Username: name, DisplayName: name, PasswordHash: "h-" + name, Role: role,
		CreatedAt: db.Now(), AllLibraries: allLibraries}
	if err := e.store.Users().Create(e.ctx, u); err != nil {
		e.t.Fatal(err)
	}
	return u
}

func (e *env) item(title string) *domain.Item {
	e.t.Helper()
	now := db.Now()
	lib := &domain.Library{ID: db.NewID(), Name: "Lib " + title, Kind: domain.LibraryMovies, CreatedAt: now, UpdatedAt: now, Paths: []string{"/m/" + title}}
	if err := e.store.Libraries().Insert(e.ctx, lib); err != nil {
		e.t.Fatal(err)
	}
	it := &domain.Item{ID: db.NewID(), LibraryID: lib.ID, Kind: domain.ItemMovie, GroupKey: "movie:" + title, Title: title,
		SortTitle: title, AddedAt: now, UpdatedAt: now, SearchText: title}
	if err := e.store.Items().Insert(e.ctx, it); err != nil {
		e.t.Fatal(err)
	}
	return it
}

func (e *env) prefs(u *domain.User, email, topic string, routes map[string][]string) {
	e.t.Helper()
	if _, err := e.svc.SavePrefs(e.ctx, u, Prefs{Email: email, NtfyTopic: topic, Routes: routes}); err != nil {
		e.t.Fatal(err)
	}
}

func str(s string) *string { return &s }

// deliveries lists the delivery jobs.
func (e *env) deliveries() ([]*domain.Job, error) {
	all, err := e.store.Jobs().List(e.ctx, 500)
	var out []*domain.Job
	for _, j := range all {
		if j.Kind == KindDeliver {
			out = append(out, j)
		}
	}
	return out, err
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// hit is one request the stand-in HTTP server got.
type hit struct {
	Path   string
	Header http.Header
	Body   []byte
}

type fake struct {
	*httptest.Server
	mu     sync.Mutex
	hits   []hit
	status int
}

func newFake(t *testing.T, status int) *fake {
	f := &fake{status: status}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.hits = append(f.hits, hit{r.URL.Path, r.Header.Clone(), b})
		st := f.status
		f.mu.Unlock()
		w.WriteHeader(st)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fake) got() []hit {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]hit(nil), f.hits...)
}

func (f *fake) setStatus(s int) {
	f.mu.Lock()
	f.status = s
	f.mu.Unlock()
}

func (e *env) channel(in ChannelInput) *domain.NotifyChannel {
	e.t.Helper()
	c, err := e.svc.SaveChannel(e.ctx, "", in)
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}

func ntfyIn(url, token string) ChannelInput {
	in := ChannelInput{Kind: domain.ChannelNtfy, Name: "ntfy", Config: Config{URL: url}, AllowLocal: true}
	if token != "" {
		in.Secret = &token
	}
	return in
}

// ── addresses ────────────────────────────────────────────────────────────

func TestCheckIP(t *testing.T) {
	refused := []string{"127.0.0.1", "127.8.9.1", "::1", "10.1.2.3", "172.16.0.1", "172.31.255.255", "192.168.1.1", "169.254.169.254",
		"169.254.0.1", "fe80::1", "fd00:ec2::254", "100.64.0.1", "0.0.0.0", "::", "::ffff:127.0.0.1", "::ffff:10.0.0.1",
		"64:ff9b::7f00:1", "2002:7f00:1::", "224.0.0.1", "ff02::1", "fc00::1", "fd12:3456::1", "198.18.0.1"}
	for _, a := range refused {
		if err := CheckIP(netip.MustParseAddr(a), false); !errors.Is(err, ErrBlockedAddress) {
			t.Errorf("%s was allowed", a)
		}
	}
	allowed := []string{"8.8.8.8", "1.1.1.1", "93.184.216.34", "2606:4700:4700::1111", "172.32.0.1", "11.0.0.1"}
	for _, a := range allowed {
		if err := CheckIP(netip.MustParseAddr(a), false); err != nil {
			t.Errorf("%s was refused: %v", a, err)
		}
	}
	// The override opens the local network, never the metadata addresses.
	for _, a := range []string{"127.0.0.1", "10.1.2.3", "192.168.1.1", "::1", "fd12:3456::1", "100.64.0.1"} {
		if err := CheckIP(netip.MustParseAddr(a), true); err != nil {
			t.Errorf("%s refused with the override: %v", a, err)
		}
	}
	for _, a := range []string{"169.254.169.254", "fd00:ec2::254", "fe80::1", "0.0.0.0", "::ffff:169.254.169.254", "224.0.0.1"} {
		if err := CheckIP(netip.MustParseAddr(a), true); !errors.Is(err, ErrBlockedAddress) {
			t.Errorf("%s allowed with the override", a)
		}
	}
}

func TestSaveRefusesLiteralLocalAddresses(t *testing.T) {
	e := newEnv(t)
	for _, u := range []string{"http://127.0.0.1:8080", "http://[::1]/", "http://169.254.169.254/latest", "http://10.0.0.5", "http://192.168.0.2:9"} {
		in := ntfyIn(u, "")
		in.AllowLocal = false
		if _, err := e.svc.SaveChannel(e.ctx, "", in); !errors.Is(err, ErrBadInput) {
			t.Errorf("%s: %v", u, err)
		}
	}
	// The override allows a LAN address but never the metadata service.
	if _, err := e.svc.SaveChannel(e.ctx, "", ntfyIn("http://192.168.0.2:8080", "")); err != nil {
		t.Errorf("LAN with override: %v", err)
	}
	if _, err := e.svc.SaveChannel(e.ctx, "", ntfyIn("http://169.254.169.254/", "")); !errors.Is(err, ErrBadInput) {
		t.Errorf("metadata with override: %v", err)
	}
	for _, u := range []string{"ftp://ntfy.example", "file:///etc/passwd", "ntfy.example", "http://user:pw@ntfy.example", "http://ntfy.example/?x=1", "gopher://x"} {
		if _, err := e.svc.SaveChannel(e.ctx, "", ntfyIn(u, "")); !errors.Is(err, ErrBadInput) {
			t.Errorf("%s accepted: %v", u, err)
		}
	}
}

func TestSendRefusesLocalAddresses(t *testing.T) {
	e := newEnv(t)
	srv := newFake(t, 200)
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	prefsUser := e.user("p", domain.RoleUser, true)
	e.prefs(prefsUser, "", "topic", nil)
	msg := Message{Event: KindAnnouncement, Title: "t", Topic: "topic"}

	// Stored with the override, then the override is taken away: the
	// connection is still refused (the check is at dial time).
	c := e.channel(ntfyIn(srv.URL, ""))
	c.AllowLocal = false
	tg, err := e.svc.target(c)
	if err != nil {
		t.Fatal(err)
	}
	err = e.svc.transmit(e.ctx, tg, msg)
	if err == nil || !strings.Contains(err.Error(), "plain http is only allowed") {
		t.Fatalf("loopback by address: %v", err)
	}
	// A name that resolves to loopback is no better than the address.
	c.Config = fmt.Sprintf(`{"url":"http://localhost:%d"}`, port)
	tg, _ = e.svc.target(c)
	if err = e.svc.transmit(e.ctx, tg, msg); err == nil || !strings.Contains(err.Error(), "plain http is only allowed") {
		t.Fatalf("localhost by name: %v", err)
	}
	// The metadata address, with the override on.
	c.AllowLocal = true
	c.Config = `{"url":"http://169.254.169.254/latest"}`
	tg, _ = e.svc.target(c)
	if err = e.svc.transmit(e.ctx, tg, msg); err == nil || !strings.Contains(err.Error(), "private or reserved") {
		t.Fatalf("metadata: %v", err)
	}
	var se *sendError
	if !errors.As(err, &se) || se.retry {
		t.Fatalf("a refused address must not be retried: %v", err)
	}
	if n := len(srv.got()); n != 0 {
		t.Fatalf("the server was contacted %d times", n)
	}
	// With the override, by name and by address, it goes through.
	for _, u := range []string{srv.URL, fmt.Sprintf("http://localhost:%d", port)} {
		c.Config = fmt.Sprintf(`{"url":%q}`, u)
		tg, _ = e.svc.target(c)
		if err := e.svc.transmit(e.ctx, tg, msg); err != nil {
			t.Fatalf("%s with the override: %v", u, err)
		}
	}
	if n := len(srv.got()); n != 2 {
		t.Fatalf("hits: %d", n)
	}
}

func TestRedirects(t *testing.T) {
	e := newEnv(t)
	other := newFake(t, 200)
	same := http.NewServeMux()
	var sameHits int
	same.HandleFunc("/start", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/final", http.StatusTemporaryRedirect)
	})
	same.HandleFunc("/final", func(w http.ResponseWriter, r *http.Request) { sameHits++ })
	same.HandleFunc("/away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/stolen", http.StatusTemporaryRedirect)
	})
	srv := httptest.NewServer(same)
	defer srv.Close()

	c := e.channel(ntfyIn(srv.URL+"/start", "tok"))
	tg, _ := e.svc.target(c)
	if err := e.svc.transmit(e.ctx, tg, Message{Title: "x", Topic: "t"}); err != nil || sameHits != 1 {
		t.Fatalf("redirect to the same host: %v (%d)", err, sameHits)
	}
	c.Config = fmt.Sprintf(`{"url":%q}`, srv.URL+"/away")
	tg, _ = e.svc.target(c)
	err := e.svc.transmit(e.ctx, tg, Message{Title: "x", Topic: "t"})
	if err == nil || !strings.Contains(err.Error(), "another host") {
		t.Fatalf("redirect away: %v", err)
	}
	if len(other.got()) != 0 {
		t.Fatalf("the redirect target got a request with the token: %+v", other.got())
	}
}

// ── secrets ──────────────────────────────────────────────────────────────

func TestSecretsNeverReturned(t *testing.T) {
	e := newEnv(t)
	c, err := e.svc.SaveChannel(e.ctx, "", ChannelInput{Kind: domain.ChannelSMTP, Name: "mail", AllowLocal: true,
		Config: Config{Host: "127.0.0.1", Port: 2525, Security: "starttls", User: "u", From: "m@example.com"}, Secret: str("hunter2-secret")})
	if err != nil {
		t.Fatal(err)
	}
	if c.SecretEnc == "" || strings.Contains(c.SecretEnc, "hunter2") {
		t.Fatalf("secret at rest: %q", c.SecretEnc)
	}
	b, _ := json.Marshal(ViewOf(c))
	if strings.Contains(string(b), "hunter2") || strings.Contains(string(b), c.SecretEnc) || !strings.Contains(string(b), `"hasSecret":true`) {
		t.Fatalf("view leaks: %s", b)
	}
	// Changing something else keeps the secret.
	in := ChannelInput{Kind: domain.ChannelSMTP, Name: "mail 2", AllowLocal: true,
		Config: Config{Host: "127.0.0.1", Port: 2525, Security: "starttls", User: "u", From: "m@example.com"}}
	c2, err := e.svc.SaveChannel(e.ctx, c.ID, in)
	if err != nil || c2.SecretEnc != c.SecretEnc {
		t.Fatalf("keep secret: %v", err)
	}
}

func TestSecretOnlyGoesToItsAddress(t *testing.T) {
	e := newEnv(t)
	a, b := newFake(t, 200), newFake(t, 200)
	c := e.channel(ntfyIn(a.URL, "token-for-a"))

	// A new address without the secret: refused, not carried over.
	in := ntfyIn(b.URL, "")
	if _, err := e.svc.SaveChannel(e.ctx, c.ID, in); !errors.Is(err, ErrBadInput) {
		t.Fatalf("address changed, secret kept: %v", err)
	}
	// The secret removed together with the address is fine.
	in.Secret = str("")
	if _, err := e.svc.SaveChannel(e.ctx, c.ID, in); err != nil {
		t.Fatal(err)
	}
	got, _ := e.store.Channels().Get(e.ctx, c.ID)
	if got.SecretEnc != "" {
		t.Fatal("the old secret is still stored")
	}
	tg, _ := e.svc.target(got)
	if err := e.svc.transmit(e.ctx, tg, Message{Title: "x", Topic: "t"}); err != nil {
		t.Fatal(err)
	}
	if len(a.got()) != 0 || len(b.got()) != 1 || b.got()[0].Header.Get("Authorization") != "" {
		t.Fatalf("a: %d b: %+v", len(a.got()), b.got())
	}
	// A new secret with the new address.
	in.Secret = str("token-for-b")
	if _, err := e.svc.SaveChannel(e.ctx, c.ID, in); err != nil {
		t.Fatal(err)
	}
	got, _ = e.store.Channels().Get(e.ctx, c.ID)
	tg, _ = e.svc.target(got)
	_ = e.svc.transmit(e.ctx, tg, Message{Title: "x", Topic: "t"})
	if h := b.got(); len(h) != 2 || h[1].Header.Get("Authorization") != "Bearer token-for-b" {
		t.Fatalf("b: %+v", h)
	}
	for _, h := range a.got() {
		if strings.Contains(h.Header.Get("Authorization"), "token") {
			t.Fatal("the first server got a token")
		}
	}
	// SMTP: host change without the password.
	m, err := e.svc.SaveChannel(e.ctx, "", ChannelInput{Kind: domain.ChannelSMTP, Name: "m", AllowLocal: true,
		Config: Config{Host: "mail.example.com", Security: "starttls", User: "u", From: "m@example.com"}, Secret: str("pw")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.SaveChannel(e.ctx, m.ID, ChannelInput{Kind: domain.ChannelSMTP, Name: "m", AllowLocal: true,
		Config: Config{Host: "evil.example.com", Security: "starttls", User: "u", From: "m@example.com"}})
	if !errors.Is(err, ErrBadInput) {
		t.Fatalf("smtp host changed, password kept: %v", err)
	}
}

func TestErrorsHideSecrets(t *testing.T) {
	e := newEnv(t)
	// Nothing listens on port 1: the error comes from the transport.
	token := "very-secret-token-123"
	c := e.channel(ntfyIn("http://127.0.0.1:1/path-"+token, token))
	tg, _ := e.svc.target(c)
	err := e.svc.transmit(e.ctx, tg, Message{Title: "x", Topic: "t"})
	if err == nil {
		t.Fatal("no error")
	}
	if strings.Contains(err.Error(), token) || strings.Contains(err.Error(), "127.0.0.1:1/path") {
		t.Fatalf("error leaks: %v", err)
	}
	// A Discord webhook address is the secret: it is hidden whole and in pieces.
	hook := "https://discord.com/api/webhooks/123456789012345678/AbCdEfGhIjKlMnOpQrStUvWxYz0123456789"
	msg := redact("Post \""+hook+"\": dial tcp: lookup discord.com; token AbCdEfGhIjKlMnOpQrStUvWxYz0123456789 failed", hook)
	if strings.Contains(msg, "AbCdEf") || strings.Contains(msg, "123456789012345678") {
		t.Fatalf("redact: %s", msg)
	}
	// A server error that echoes the key stays out too: only the status shows.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		_, _ = w.Write([]byte("bad key " + r.Header.Get("X-Gotify-Key")))
	}))
	defer srv.Close()
	g := e.channel(ChannelInput{Kind: domain.ChannelGotify, Name: "g", Config: Config{URL: srv.URL}, Secret: str("gotify-app-token"), AllowLocal: true})
	tg, _ = e.svc.target(g)
	err = e.svc.transmit(e.ctx, tg, Message{Title: "x"})
	if err == nil || strings.Contains(err.Error(), "gotify-app-token") {
		t.Fatalf("gotify: %v", err)
	}
	// The job error recorded on the channel and the job carries no secret either.
	if err := e.svc.attempt(e.ctx, g, Message{Title: "x"}); err == nil {
		t.Fatal("expected an error")
	}
	got, _ := e.store.Channels().Get(e.ctx, g.ID)
	if strings.Contains(got.LastStatus, "gotify-app-token") || got.LastStatus == "ok" || got.LastStatus == "" {
		t.Fatalf("status: %q", got.LastStatus)
	}
}

// ── HTTP channels ────────────────────────────────────────────────────────

func TestWebhookSigned(t *testing.T) {
	e := newEnv(t)
	srv := newFake(t, 200)
	c := e.channel(ChannelInput{Kind: domain.ChannelWebhook, Name: "hook", Config: Config{URL: srv.URL}, Secret: str("signing-key"), AllowLocal: true})
	tg, _ := e.svc.target(c)
	if err := e.svc.transmit(e.ctx, tg, Message{Event: KindProblem, Title: "Disk full", Body: "99%"}); err != nil {
		t.Fatal(err)
	}
	h := srv.got()[0]
	if h.Header.Get("X-Muncher-Signature") != Sign("signing-key", h.Body) || !strings.HasPrefix(h.Header.Get("X-Muncher-Signature"), "sha256=") {
		t.Fatalf("signature: %q", h.Header.Get("X-Muncher-Signature"))
	}
	var body WebhookBody
	if err := json.Unmarshal(h.Body, &body); err != nil || body.Event != KindProblem || body.Title != "Disk full" {
		t.Fatalf("body: %s", h.Body)
	}
	if strings.Contains(string(h.Body), "signing-key") {
		t.Fatal("the key is in the body")
	}
}

func TestDiscordDoesNotPing(t *testing.T) {
	e := newEnv(t)
	srv := newFake(t, 204)
	tg := &target{ch: &domain.NotifyChannel{Kind: domain.ChannelDiscord, AllowLocal: true}, secret: srv.URL + "/api/webhooks/1/token12345678"}
	if err := e.svc.transmit(e.ctx, tg, Message{Title: "@everyone *hi*", Body: "see @here"}); err != nil {
		t.Fatal(err)
	}
	var body struct {
		Content string `json:"content"`
		Allowed struct {
			Parse []string `json:"parse"`
		} `json:"allowed_mentions"`
	}
	if err := json.Unmarshal(srv.got()[0].Body, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Allowed.Parse) != 0 || strings.Contains(body.Content, "@everyone") || strings.Contains(body.Content, "@here") {
		t.Fatalf("discord: %+v", body)
	}
	if _, err := CheckDiscordURL("https://evil.example/api/webhooks/1/x"); err == nil {
		t.Fatal("a non-Discord host was accepted")
	}
	if _, err := CheckDiscordURL("http://discord.com/api/webhooks/1/x"); err == nil {
		t.Fatal("plain http was accepted")
	}
	if _, err := CheckDiscordURL("https://discord.com/api/webhooks/1/x"); err != nil {
		t.Fatal(err)
	}
}

func TestNtfyAndGotifyShape(t *testing.T) {
	e := newEnv(t)
	n, g := newFake(t, 200), newFake(t, 200)
	nc := e.channel(ntfyIn(n.URL, "tk"))
	gc := e.channel(ChannelInput{Kind: domain.ChannelGotify, Name: "g", Config: Config{URL: g.URL + "/"}, Secret: str("app"), AllowLocal: true})
	for _, c := range []*domain.NotifyChannel{nc, gc} {
		tg, _ := e.svc.target(c)
		if err := e.svc.transmit(e.ctx, tg, Message{Title: "Hello", Body: "World", Topic: "mytopic"}); err != nil {
			t.Fatal(err)
		}
	}
	nh, gh := n.got()[0], g.got()[0]
	if nh.Header.Get("Authorization") != "Bearer tk" || !strings.Contains(string(nh.Body), `"topic":"mytopic"`) {
		t.Fatalf("ntfy: %+v %s", nh.Header, nh.Body)
	}
	if gh.Path != "/message" || gh.Header.Get("X-Gotify-Key") != "app" || !strings.Contains(string(gh.Body), `"title":"Hello"`) {
		t.Fatalf("gotify: %s %+v %s", gh.Path, gh.Header, gh.Body)
	}
}

// ── e-mail ───────────────────────────────────────────────────────────────

type mailMsg struct {
	From string
	To   []string
	Data string
}

type smtpFake struct {
	ln       net.Listener
	tlsConf  *tls.Config
	implicit bool
	starttls bool
	user     string
	pass     string
	mu       sync.Mutex
	msgs     []mailMsg
	authOK   int
	authBad  int
}

func selfSigned(t *testing.T) (*tls.Config, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}, pool
}

func newSMTP(t *testing.T, implicit, starttls bool) (*smtpFake, *tls.Config) {
	t.Helper()
	serverTLS, pool := selfSigned(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &smtpFake{ln: ln, tlsConf: serverTLS, implicit: implicit, starttls: starttls, user: "mailer", pass: "mail-pass-1"}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f, &tls.Config{RootCAs: pool}
}

func (f *smtpFake) port() int { return f.ln.Addr().(*net.TCPAddr).Port }

func (f *smtpFake) serve(c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	if f.implicit {
		c = tls.Server(c, f.tlsConf)
	}
	secure := f.implicit
	r := bufio.NewReader(c)
	say := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
	say("220 localhost ready")
	var cur mailMsg
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		up := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(up, "EHLO"):
			say("250-localhost")
			if f.starttls && !secure {
				say("250-STARTTLS")
			}
			say("250 AUTH PLAIN")
		case up == "STARTTLS":
			say("220 go ahead")
			c = tls.Server(c, f.tlsConf)
			r = bufio.NewReader(c)
			say2 := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
			_ = say2
			secure = true
		case strings.HasPrefix(up, "AUTH PLAIN"):
			raw, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(line[len("AUTH PLAIN"):]))
			parts := strings.Split(string(raw), "\x00")
			f.mu.Lock()
			if secure && len(parts) == 3 && parts[1] == f.user && parts[2] == f.pass {
				f.authOK++
				f.mu.Unlock()
				say("235 ok")
			} else {
				f.authBad++
				f.mu.Unlock()
				say("535 5.7.8 bad credentials")
			}
		case strings.HasPrefix(up, "MAIL FROM:"):
			cur = mailMsg{From: strings.Trim(line[len("MAIL FROM:"):], "<> ")}
			say("250 ok")
		case strings.HasPrefix(up, "RCPT TO:"):
			cur.To = append(cur.To, strings.Trim(line[len("RCPT TO:"):], "<> "))
			say("250 ok")
		case up == "DATA":
			say("354 go")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(strings.TrimPrefix(l, "."))
			}
			cur.Data = b.String()
			f.mu.Lock()
			f.msgs = append(f.msgs, cur)
			f.mu.Unlock()
			say("250 queued")
		case up == "QUIT":
			say("221 bye")
			return
		default:
			say("502 what")
		}
	}
}

func (f *smtpFake) messages() []mailMsg {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]mailMsg(nil), f.msgs...)
}

func mailInput(f *smtpFake, security string) ChannelInput {
	return ChannelInput{Kind: domain.ChannelSMTP, Name: "mail", AllowLocal: true, Secret: str("mail-pass-1"),
		Config: Config{Host: "127.0.0.1", Port: f.port(), Security: security, User: "mailer", From: "muncher@example.com", FromName: "Muncher"}}
}

// parts decodes a multipart/alternative message.
func parts(t *testing.T, raw string) (header mail.Header, plain, htmlPart string) {
	t.Helper()
	m, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("message does not parse: %v\n%s", err, raw)
	}
	mt, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/alternative" {
		t.Fatalf("content type %q: %v", m.Header.Get("Content-Type"), err)
	}
	mr := multipart.NewReader(m.Body, params["boundary"])
	for {
		p, err := mr.NextPart()
		if err != nil {
			break
		}
		b, _ := io.ReadAll(quotedprintable.NewReader(p))
		switch {
		case strings.HasPrefix(p.Header.Get("Content-Type"), "text/plain"):
			plain = string(b)
		case strings.HasPrefix(p.Header.Get("Content-Type"), "text/html"):
			htmlPart = string(b)
		}
	}
	return m.Header, plain, htmlPart
}

func TestMailSecurityModes(t *testing.T) {
	for _, mode := range []string{"starttls", "tls"} {
		t.Run(mode, func(t *testing.T) {
			e := newEnv(t)
			f, clientTLS := newSMTP(t, mode == "tls", mode == "starttls")
			e.svc.TLS = clientTLS
			c := e.channel(mailInput(f, mode))
			tg, _ := e.svc.target(c)
			err := e.svc.transmit(e.ctx, tg, Message{Event: KindAnnouncement, Title: "Hello", Body: "line one\nline two", Email: "alice@example.com"})
			if err != nil {
				t.Fatal(err)
			}
			msgs := f.messages()
			if len(msgs) != 1 || msgs[0].From != "muncher@example.com" || len(msgs[0].To) != 1 || msgs[0].To[0] != "alice@example.com" || f.authOK != 1 {
				t.Fatalf("got %+v (auth %d)", msgs, f.authOK)
			}
			h, plain, _ := parts(t, msgs[0].Data)
			subj, _ := new(mime.WordDecoder).DecodeHeader(h.Get("Subject"))
			if subj != "Hello" || !strings.Contains(plain, "line one") || h.Get("From") != `"Muncher" <muncher@example.com>` {
				t.Fatalf("subject %q from %q plain %q", subj, h.Get("From"), plain)
			}
		})
	}
}

func TestMailRefusesWithoutEncryptionWhenAsked(t *testing.T) {
	e := newEnv(t)
	f, clientTLS := newSMTP(t, false, false) // offers no STARTTLS
	e.svc.TLS = clientTLS
	in := mailInput(f, "starttls")
	c := e.channel(in)
	tg, _ := e.svc.target(c)
	err := e.svc.transmit(e.ctx, tg, Message{Title: "x", Email: "alice@example.com"})
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("downgrade: %v", err)
	}
	if len(f.messages()) != 0 || f.authOK+f.authBad != 0 {
		t.Fatal("something was sent without encryption")
	}
	// A password cannot be configured over a plain connection.
	in.Config.Security = "none"
	if _, err := e.svc.SaveChannel(e.ctx, "", in); !errors.Is(err, ErrBadInput) {
		t.Fatalf("password over none: %v", err)
	}
}

func TestMailWrongPassword(t *testing.T) {
	e := newEnv(t)
	f, clientTLS := newSMTP(t, false, true)
	e.svc.TLS = clientTLS
	in := mailInput(f, "starttls")
	in.Secret = str("wrong-password-xyz")
	c := e.channel(in)
	tg, _ := e.svc.target(c)
	err := e.svc.transmit(e.ctx, tg, Message{Title: "x", Email: "alice@example.com"})
	if err == nil || strings.Contains(err.Error(), "wrong-password-xyz") || strings.Contains(err.Error(), "mail-pass-1") {
		t.Fatalf("auth error: %v", err)
	}
	var se *sendError
	if !errors.As(err, &se) || se.retry {
		t.Fatalf("a refused password must not be retried: %v", err)
	}
}

func TestMailHeaderInjectionAndHTML(t *testing.T) {
	e := newEnv(t)
	f, clientTLS := newSMTP(t, false, true)
	e.svc.TLS = clientTLS
	in := mailInput(f, "starttls")
	in.Config.FromName = "Muncher\r\nBcc: evil@example.com"
	c := e.channel(in)
	tg, _ := e.svc.target(c)
	evil := "Sale\r\nBcc: evil@example.com\r\nX-Injected: yes"
	err := e.svc.transmit(e.ctx, tg, Message{Event: KindAnnouncement, Title: evil,
		Body: "<script>alert(1)</script> & \"quotes\"\r\n.\r\nQUIT", Email: "alice@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	msgs := f.messages()
	if len(msgs) != 1 || len(msgs[0].To) != 1 {
		t.Fatalf("messages: %+v", msgs)
	}
	h, plain, htmlPart := parts(t, msgs[0].Data)
	for _, k := range []string{"Bcc", "X-Injected"} {
		if h.Get(k) != "" {
			t.Errorf("header %s was injected: %q", k, h.Get(k))
		}
	}
	if strings.ContainsAny(h.Get("From"), "\r\n") || len(h["From"]) != 1 {
		t.Errorf("From: %q", h["From"])
	}
	line, err := buildMail(mail.Address{Name: "A\r\nBcc: x@example.com", Address: "m@example.com"}, "a@example.com", Message{Title: "t"}, time.Now())
	if err != nil || strings.Contains(string(line), "\r\nBcc:") {
		t.Errorf("sender name: %v\n%s", err, line)
	}
	subj, _ := new(mime.WordDecoder).DecodeHeader(h.Get("Subject"))
	if strings.ContainsAny(subj, "\r\n") || !strings.HasPrefix(subj, "Sale") {
		t.Errorf("subject %q", subj)
	}
	if strings.Contains(htmlPart, "<script>") || !strings.Contains(htmlPart, "&lt;script&gt;") || !strings.Contains(htmlPart, "&amp;") {
		t.Errorf("html not escaped: %s", htmlPart)
	}
	if !strings.Contains(plain, "<script>") { // plain text shows what was written
		t.Errorf("plain: %s", plain)
	}
	// The raw lines of the message never start a new SMTP command: the lone
	// dot and QUIT stayed inside the body.
	if len(msgs) != 1 {
		t.Fatal("body split the session")
	}
}

func TestBuildMailRejectsBadRecipients(t *testing.T) {
	from := mail.Address{Name: "M", Address: "m@example.com"}
	for _, to := range []string{"a@example.com\r\nBcc: b@example.com", "A <a@example.com>", "a@example.com, b@example.com", "not an address", "", "a@@b"} {
		if _, err := buildMail(from, to, Message{Title: "t"}, time.Now()); err == nil {
			t.Errorf("%q accepted", to)
		}
	}
	b, err := buildMail(from, "a@example.com", Message{Title: "t"}, time.Now())
	if err != nil || strings.Count(string(b), "\r\nTo: ") != 1 {
		t.Fatalf("%v %s", err, b)
	}
}

// ── people's choices ─────────────────────────────────────────────────────

func TestPrefsValidation(t *testing.T) {
	e := newEnv(t)
	alice := e.user("alice", domain.RoleUser, true)
	admin := e.user("root", domain.RoleOwner, true)
	ntfy := e.channel(ntfyIn("http://192.168.0.9", ""))
	gotify := e.channel(ChannelInput{Kind: domain.ChannelGotify, Name: "g", Config: Config{URL: "http://192.168.0.10"}, Secret: str("t"), AllowLocal: true})
	cases := []Prefs{
		{Email: "a@example.com\r\nBcc: b@example.com"},
		{Email: "Alice <a@example.com>"},
		{Email: "a@example.com,b@example.com"},
		{Email: "nope"},
		{NtfyTopic: "has space"},
		{NtfyTopic: "../admin"},
		{NtfyTopic: strings.Repeat("a", 65)},
		{Routes: map[string][]string{"server.problem": {ntfy.ID}}},   // admin events: admins only
		{Routes: map[string][]string{"made.up": {ntfy.ID}}},          // unknown event
		{Routes: map[string][]string{"library.new": {"no-such-id"}}}, // unknown channel
		{Routes: map[string][]string{"library.new": {gotify.ID}}},    // shared channels are not personal
	}
	for i, in := range cases {
		if _, err := e.svc.SavePrefs(e.ctx, alice, in); !errors.Is(err, ErrBadInput) {
			t.Errorf("case %d accepted: %v", i, err)
		}
	}
	v, err := e.svc.SavePrefs(e.ctx, alice, Prefs{Email: "a@example.com", NtfyTopic: "alice_1", Routes: map[string][]string{"library.new": {ntfy.ID, ntfy.ID}}})
	if err != nil || len(v.Routes["library.new"]) != 1 || len(v.Channels) != 1 || v.Channels[0].ID != ntfy.ID {
		t.Fatalf("%+v %v", v, err)
	}
	for _, ev := range v.Events {
		if ev == KindProblem {
			t.Fatal("a user is offered admin events")
		}
	}
	if _, err := e.svc.SavePrefs(e.ctx, admin, Prefs{Routes: map[string][]string{"server.problem": {ntfy.ID}}}); err != nil {
		t.Fatalf("admin events for an admin: %v", err)
	}
}

func TestChannelKindEventRules(t *testing.T) {
	e := newEnv(t)
	in := ChannelInput{Kind: domain.ChannelDiscord, Name: "d", Secret: str("https://discord.com/api/webhooks/1/abcdefgh"), Events: []string{"library.new"}}
	if _, err := e.svc.SaveChannel(e.ctx, "", in); !errors.Is(err, ErrBadInput) {
		t.Fatalf("a shared channel carries titles: %v", err)
	}
	in.Events = nil
	c, err := e.svc.SaveChannel(e.ctx, "", in)
	if err != nil {
		t.Fatal(err)
	}
	v := ViewOf(c)
	if !v.Shared || len(v.Events) != 2 || v.Config.URL != "" {
		t.Fatalf("view: %+v", v)
	}
	if _, err := e.svc.SaveChannel(e.ctx, "", ChannelInput{Kind: domain.ChannelDiscord, Name: "d2", Secret: str("https://example.com/api/webhooks/1/x")}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("not discord: %v", err)
	}
	if _, err := e.svc.SaveChannel(e.ctx, "", ChannelInput{Kind: domain.ChannelGotify, Name: "g", Config: Config{URL: "https://gotify.example"}}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("gotify without token: %v", err)
	}
	if _, err := e.svc.SaveChannel(e.ctx, "", ChannelInput{Kind: "carrier", Name: "x"}); !errors.Is(err, ErrBadInput) {
		t.Fatal("unknown kind")
	}
	if _, err := e.svc.SaveChannel(e.ctx, c.ID, ChannelInput{Kind: domain.ChannelWebhook, Name: "x", Config: Config{URL: "https://hook.example"}}); !errors.Is(err, ErrBadInput) {
		t.Fatal("kind changed")
	}
}

// ── delivery ─────────────────────────────────────────────────────────────

func TestDeliveryFiltersByAccess(t *testing.T) {
	e := newEnv(t)
	srv := newFake(t, 200)
	ch := e.channel(ntfyIn(srv.URL, ""))
	secret := e.item("Secret Film")
	alice := e.user("alice", domain.RoleUser, false) // no library granted
	bob := e.user("bob", domain.RoleUser, true)
	route := map[string][]string{"library.new": {ch.ID}}
	e.prefs(alice, "", "alice-topic", route)
	e.prefs(bob, "", "bob-topic", route)
	e.start()

	// Both are told in the app (the caller decides who; NewTitles only
	// asks those who may see it), but nothing goes out for alice.
	for _, u := range []*domain.User{alice, bob} {
		if err := e.svc.Send(e.ctx, u.ID, KindNewTitles, "New: Secret Film", "", "/item/"+secret.ID); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "bob's message", func() bool { return len(srv.got()) >= 1 })
	time.Sleep(300 * time.Millisecond)
	hits := srv.got()
	if len(hits) != 1 || !strings.Contains(string(hits[0].Body), "bob-topic") || strings.Contains(string(hits[0].Body), "alice-topic") {
		t.Fatalf("hits: %d %s", len(hits), hits[0].Body)
	}

	// Access withdrawn after queueing: bob loses the library, nothing goes out.
	if err := e.store.Users().SetLibraries(e.ctx, bob.ID, nil); err != nil {
		t.Fatal(err)
	}
	b2 := *bob
	b2.AllLibraries = false
	if err := e.store.Users().Update(e.ctx, &b2); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Send(e.ctx, bob.ID, KindNewTitles, "New: Secret Film", "", "/item/"+secret.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond)
	if n := len(srv.got()); n != 1 {
		t.Fatalf("after losing access: %d messages", n)
	}
}

func TestOnlyChosenEventsAndOnlyEnabledPeople(t *testing.T) {
	e := newEnv(t)
	srv := newFake(t, 200)
	ch := e.channel(ntfyIn(srv.URL, ""))
	alice := e.user("alice", domain.RoleUser, true)
	bob := e.user("bob", domain.RoleUser, true)
	e.prefs(alice, "", "alice", map[string][]string{"request.approved": {ch.ID}})
	e.prefs(bob, "", "", map[string][]string{"request.approved": {ch.ID}}) // chose ntfy but gave no topic
	e.start()
	send := func(u *domain.User, kind string) {
		if err := e.svc.Send(e.ctx, u.ID, kind, "T "+kind, "b", "/requests"); err != nil {
			t.Fatal(err)
		}
	}
	send(alice, "request.declined") // not chosen
	send(bob, "request.approved")   // no topic
	send(alice, "request.approved")
	waitFor(t, "one message", func() bool { return len(srv.got()) >= 1 })
	time.Sleep(300 * time.Millisecond)
	if h := srv.got(); len(h) != 1 || !strings.Contains(string(h[0].Body), "request.approved") && !strings.Contains(string(h[0].Body), "T request.approved") {
		t.Fatalf("hits: %d", len(h))
	}
	// In-app notifications are unchanged.
	if n, _ := e.store.Notifications().Unread(e.ctx, alice.ID); n != 2 {
		t.Fatalf("in-app: %d", n)
	}
	// A disabled channel and a removed one send nothing.
	c, _ := e.store.Channels().Get(e.ctx, ch.ID)
	c.Enabled = false
	_ = e.store.Channels().Update(e.ctx, c)
	send(alice, "request.approved")
	time.Sleep(300 * time.Millisecond)
	if n := len(srv.got()); n != 1 {
		t.Fatalf("disabled channel sent: %d", n)
	}
}

func TestAdminAlertsReachAdminsAndSharedChannelsOnce(t *testing.T) {
	e := newEnv(t)
	personal, shared := newFake(t, 200), newFake(t, 200)
	nc := e.channel(ntfyIn(personal.URL, ""))
	gc := e.channel(ChannelInput{Kind: domain.ChannelGotify, Name: "g", Config: Config{URL: shared.URL}, Secret: str("app-token"), AllowLocal: true})
	root := e.user("root", domain.RoleOwner, true)
	root2 := e.user("root2", domain.RoleAdmin, true)
	user := e.user("user", domain.RoleUser, true)
	e.prefs(root, "", "root", map[string][]string{KindProblem: {nc.ID}})
	e.prefs(user, "", "user", map[string][]string{"library.new": {nc.ID}})
	_ = root2
	e.start()
	e.svc.ToAdmins(e.ctx, "Disk is full", "99%", "/admin")
	waitFor(t, "alert", func() bool { return len(personal.got()) >= 1 && len(shared.got()) >= 1 })
	time.Sleep(300 * time.Millisecond)
	if len(personal.got()) != 1 || !strings.Contains(string(personal.got()[0].Body), `"topic":"root"`) {
		t.Fatalf("personal: %d", len(personal.got()))
	}
	if len(shared.got()) != 1 || shared.got()[0].Header.Get("X-Gotify-Key") != "app-token" {
		t.Fatalf("shared: %d", len(shared.got()))
	}
	// The same alert within the hour is not repeated (as before).
	e.svc.ToAdmins(e.ctx, "Disk is full", "99%", "/admin")
	time.Sleep(200 * time.Millisecond)
	if len(shared.got()) != 1 {
		t.Fatal("the shared channel heard it twice")
	}
	_ = gc
	// A user's own events never go to the shared channel.
	if err := e.svc.Send(e.ctx, user.ID, "library.new", "New: X", "", "/library/x"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if len(shared.got()) != 1 {
		t.Fatal("personal news reached the shared channel")
	}
	// Someone who was an admin and is not any more hears nothing of admin alerts.
	demoted := *root
	demoted.Role = domain.RoleUser
	if err := e.store.Users().Update(e.ctx, &demoted); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Send(e.ctx, root.ID, KindProblem, "Another", "", ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if len(personal.got()) != 2 { // the user's own news, above; nothing for the former admin
		t.Fatalf("a former admin got an alert: %d", len(personal.got()))
	}
}

func TestRetriesAndPermanentFailures(t *testing.T) {
	e := newEnv(t)
	srv := newFake(t, 503)
	ch := e.channel(ntfyIn(srv.URL, ""))
	alice := e.user("alice", domain.RoleUser, true)
	root := e.user("root", domain.RoleOwner, true)
	e.prefs(alice, "", "alice", map[string][]string{"request.approved": {ch.ID}})
	e.start()
	go e.svc.Run(e.ctx)

	// 503: tried once, queued again with the error (not reported yet).
	if err := e.svc.Send(e.ctx, alice.ID, "request.approved", "Approved", "", "/requests"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first attempt", func() bool { return len(srv.got()) == 1 })
	var j *domain.Job
	waitFor(t, "job queued again", func() bool {
		js, _ := e.deliveries()
		if len(js) == 1 && js[0].State == domain.JobQueued && js[0].Attempts == 1 {
			j = js[0]
			return true
		}
		return false
	})
	if j.MaxAttempts != deliverAttempts || !strings.Contains(j.LastError, "503") || !j.RunAt.After(time.Now().Add(5*time.Second)) {
		t.Fatalf("retry: %+v", j)
	}
	if n, _ := e.store.Notifications().Unread(e.ctx, root.ID); n != 0 {
		t.Fatalf("admin told after the first failure: %d", n)
	}

	// 400: not retried; the admin is told in the app, and only there.
	srv.setStatus(400)
	if err := e.svc.Send(e.ctx, alice.ID, "request.approved", "Approved 2", "", "/requests"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "admin told", func() bool { n, _ := e.store.Notifications().Unread(e.ctx, root.ID); return n >= 1 })
	list, _ := e.store.Notifications().List(e.ctx, root.ID, 10)
	if list[0].Title != "A notification could not be sent" || !strings.Contains(list[0].Body, `channel "ntfy"`) {
		t.Fatalf("admin notification: %+v", list[0])
	}
	got, _ := e.store.Channels().Get(e.ctx, ch.ID)
	if !strings.Contains(got.LastStatus, "400") {
		t.Fatalf("status %q", got.LastStatus)
	}
	time.Sleep(300 * time.Millisecond)
	js, _ := e.deliveries()
	for _, j := range js {
		if j.Payload != "" && strings.Contains(j.Payload, "A notification could not be sent") {
			t.Fatal("the failure report was itself sent over a channel")
		}
	}
	if len(js) != 2 {
		t.Fatalf("jobs: %d", len(js))
	}
}

func TestRateLimitDefersInsteadOfSending(t *testing.T) {
	e := newEnv(t)
	e.svc.RatePerHour = 2
	srv := newFake(t, 200)
	ch := e.channel(ntfyIn(srv.URL, ""))
	alice := e.user("alice", domain.RoleUser, true)
	e.prefs(alice, "", "alice", map[string][]string{"request.approved": {ch.ID}})
	e.start()
	for i := 0; i < 4; i++ {
		if err := e.svc.Send(e.ctx, alice.ID, "request.approved", fmt.Sprintf("A%d", i), "", "/requests"); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "two sent", func() bool { return len(srv.got()) >= 2 })
	time.Sleep(500 * time.Millisecond)
	if n := len(srv.got()); n != 2 {
		t.Fatalf("sent %d with a limit of 2", n)
	}
	// The rest wait in the queue for the window to pass.
	js, _ := e.deliveries()
	later := 0
	for _, j := range js {
		if j.State == domain.JobQueued && j.RunAt.After(time.Now().Add(30*time.Minute)) {
			later++
		}
	}
	if later != 2 {
		t.Fatalf("deferred jobs: %d", later)
	}
	// The test button counts too.
	admin := e.user("root", domain.RoleOwner, true)
	e.prefs(admin, "", "root", nil)
	err := e.svc.TestChannel(e.ctx, ch.ID, admin)
	if !errors.Is(err, ErrBadInput) || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("test over the limit: %v", err)
	}
}

func TestTestChannel(t *testing.T) {
	e := newEnv(t)
	srv := newFake(t, 200)
	ch := e.channel(ntfyIn(srv.URL, ""))
	admin := e.user("root", domain.RoleOwner, true)
	if err := e.svc.TestChannel(e.ctx, ch.ID, admin); !errors.Is(err, ErrBadInput) {
		t.Fatalf("no topic of their own: %v", err)
	}
	e.prefs(admin, "", "root-topic", nil)
	if err := e.svc.TestChannel(e.ctx, ch.ID, admin); err != nil {
		t.Fatal(err)
	}
	if h := srv.got(); len(h) != 1 || !strings.Contains(string(h[0].Body), "root-topic") {
		t.Fatalf("test message: %+v", h)
	}
	srv.setStatus(500)
	if err := e.svc.TestChannel(e.ctx, ch.ID, admin); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("test failure: %v", err)
	}
	if err := e.svc.TestChannel(e.ctx, db.NewID(), admin); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("unknown channel: %v", err)
	}
}

// ── announcements ────────────────────────────────────────────────────────

func (e *env) play(u *domain.User, it *domain.Item) {
	e.t.Helper()
	now := db.Now()
	v := &domain.Version{ID: db.NewID(), ItemID: it.ID, VersionKey: "k" + it.ID, CreatedAt: now}
	if err := e.store.Media().InsertVersion(e.ctx, v); err != nil {
		e.t.Fatal(err)
	}
	p := &domain.Play{UserID: u.ID, ItemID: it.ID, VersionID: v.ID, Method: "direct", Client: "test"}
	if err := e.store.Playback().StartPlay(e.ctx, p); err != nil {
		e.t.Fatal(err)
	}
	// The player's progress report: this is what makes it "watching now".
	if err := e.store.UserData().Upsert(e.ctx, &domain.UserItemData{UserID: u.ID, ItemID: it.ID, PositionMs: 1000, LastPlayedAt: &now, UpdatedAt: now}); err != nil {
		e.t.Fatal(err)
	}
}

func TestAnnouncements(t *testing.T) {
	e := newEnv(t)
	srv := newFake(t, 200)
	shared := newFake(t, 200)
	nc := e.channel(ntfyIn(srv.URL, ""))
	e.channel(ChannelInput{Kind: domain.ChannelWebhook, Name: "hook", Config: Config{URL: shared.URL}, Secret: str("k"), AllowLocal: true})
	admin := e.user("root", domain.RoleOwner, true)
	alice := e.user("alice", domain.RoleUser, true)
	bob := e.user("bob", domain.RoleUser, true)
	carol := e.user("carol", domain.RoleChild, true)
	gone := e.user("gone", domain.RoleUser, true)
	disabled := *gone
	disabled.Disabled = true
	if err := e.store.Users().Update(e.ctx, &disabled); err != nil {
		t.Fatal(err)
	}
	e.prefs(alice, "", "alice", map[string][]string{KindAnnouncement: {nc.ID}})
	e.prefs(bob, "", "bob", nil) // chose nothing: app only
	it := e.item("Playing Film")
	e.play(bob, it)
	sub := e.bus.Subscribe(64)
	defer sub.Close()
	e.start()

	// Limits and validation.
	for _, in := range []AnnounceInput{
		{Title: "", Audience: AudienceAll},
		{Title: strings.Repeat("x", 101), Audience: AudienceAll},
		{Title: "ok", Body: strings.Repeat("y", 1001), Audience: AudienceAll},
		{Title: "ok", Audience: "everyone"},
		{Title: "ok", Audience: AudienceUsers},
	} {
		if _, err := e.svc.Announce(e.ctx, in); !errors.Is(err, ErrBadInput) {
			t.Errorf("%+v accepted: %v", in, err)
		}
	}

	res, err := e.svc.Announce(e.ctx, AnnounceInput{Title: "Maintenance tonight\r\nat 22:00", Body: "Back by midnight", Audience: AudienceAll})
	if err != nil {
		t.Fatal(err)
	}
	if res.Recipients != 4 || res.Watching != 1 { // the disabled account is left out
		t.Fatalf("result: %+v", res)
	}
	waitFor(t, "notifications", func() bool {
		for _, u := range []*domain.User{admin, alice, bob, carol} {
			if n, _ := e.store.Notifications().Unread(e.ctx, u.ID); n != 1 {
				return false
			}
		}
		return true
	})
	for _, u := range []*domain.User{admin, alice, bob, carol} {
		list, _ := e.store.Notifications().List(e.ctx, u.ID, 5)
		if len(list) != 1 || list[0].Kind != KindAnnouncement || list[0].Title != "Maintenance tonight at 22:00" {
			t.Fatalf("%s: %+v", u.Username, list)
		}
	}
	if n, _ := e.store.Notifications().Unread(e.ctx, gone.ID); n != 0 {
		t.Fatal("a disabled account was told")
	}
	// The banner went to the person playing, and only to them.
	banners := map[string]bool{}
	deadline := time.After(time.Second)
drain:
	for {
		select {
		case ev := <-sub.C:
			if ev.Type == "announcement" {
				banners[ev.UserID] = true
			}
		case <-deadline:
			break drain
		}
	}
	if len(banners) != 1 || !banners[bob.ID] {
		t.Fatalf("banners: %v", banners)
	}
	// Alice chose ntfy for announcements; bob and the rest did not. The
	// webhook (shared) got it once.
	waitFor(t, "channel messages", func() bool { return len(srv.got()) >= 1 && len(shared.got()) >= 1 })
	time.Sleep(300 * time.Millisecond)
	if h := srv.got(); len(h) != 1 || !strings.Contains(string(h[0].Body), `"topic":"alice"`) {
		t.Fatalf("ntfy: %d", len(srv.got()))
	}
	if len(shared.got()) != 1 {
		t.Fatalf("webhook: %d", len(shared.got()))
	}

	// Chosen people: no shared channel, and only those people.
	res, err = e.svc.Announce(e.ctx, AnnounceInput{Title: "Just you", Audience: AudienceUsers, UserIDs: []string{alice.ID, gone.ID, "nobody"}})
	if err != nil || res.Recipients != 1 {
		t.Fatalf("chosen: %+v %v", res, err)
	}
	waitFor(t, "alice's second", func() bool { n, _ := e.store.Notifications().Unread(e.ctx, alice.ID); return n == 2 })
	time.Sleep(300 * time.Millisecond)
	if n, _ := e.store.Notifications().Unread(e.ctx, bob.ID); n != 1 {
		t.Fatalf("bob: %d", n)
	}
	if len(shared.got()) != 1 {
		t.Fatal("a message to chosen people went to the shared channel")
	}

	// Watching now: bob only.
	res, err = e.svc.Announce(e.ctx, AnnounceInput{Title: "Pause soon", Audience: AudienceWatching})
	if err != nil || res.Recipients != 1 || res.Watching != 1 {
		t.Fatalf("watching: %+v %v", res, err)
	}
	waitFor(t, "bob's second", func() bool { n, _ := e.store.Notifications().Unread(e.ctx, bob.ID); return n == 2 })
	if n, _ := e.store.Notifications().Unread(e.ctx, carol.ID); n != 1 {
		t.Fatalf("carol: %d", n)
	}
}
