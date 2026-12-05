package notify

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
	"muncher/internal/jobs"
)

// fakeClock is a clock a test moves by hand.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func (e *env) clock(at time.Time) *fakeClock {
	c := &fakeClock{t: at}
	e.svc.now = c.now
	return c
}

// ── rate limit: slots are reserved ahead ─────────────────────────────────

func TestReservedSlotsSpreadAFlood(t *testing.T) {
	e := newEnv(t)
	start := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	e.clock(start)
	e.svc.RatePerHour = 300
	var slots []time.Time
	for i := 0; i < 500; i++ {
		slots = append(slots, e.svc.reserve("ch", true))
	}
	if !sort.SliceIsSorted(slots, func(i, j int) bool { return slots[i].Before(slots[j]) }) {
		t.Fatal("slots are not in order")
	}
	// No rolling hour holds more than 300 slots.
	for i := 300; i < len(slots); i++ {
		if slots[i].Sub(slots[i-300]) < time.Hour {
			t.Fatalf("slot %d is less than an hour after slot %d", i, i-300)
		}
	}
	if !slots[299].Equal(start) || slots[300].Before(start.Add(time.Hour)) {
		t.Fatalf("first 300 now, then after the hour: %v %v", slots[299], slots[300])
	}
	if last := slots[499].Sub(start); last > maxQueueAge {
		t.Fatalf("500 messages need %v", last)
	}
}

func TestFloodIsQueuedByAgeNotByCount(t *testing.T) {
	e := newEnv(t)
	start := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	e.clock(start)
	srv := newFake(t, 200)
	ch := e.channel(ChannelInput{Kind: domain.ChannelGotify, Name: "g", Config: Config{URL: srv.URL}, Secret: str("tok"), AllowLocal: true})
	send := func(i int) error {
		return e.svc.deliver(e.ctx, deliverJob{ChannelID: ch.ID, Event: KindProblem, Title: fmt.Sprintf("m%d", i)})
	}
	for i := 0; i < 500; i++ {
		if err := send(i); err != nil {
			t.Fatalf("message %d: %v", i, err)
		}
	}
	if n := len(srv.got()); n != 300 {
		t.Fatalf("sent at once: %d, want 300", n)
	}
	js, _ := e.deliveries()
	if len(js) != 200 {
		t.Fatalf("queued: %d, want 200", len(js))
	}
	for _, j := range js {
		if j.RunAt.Before(start.Add(time.Hour)) || j.RunAt.After(start.Add(maxQueueAge)) {
			t.Fatalf("a message was set for %v", j.RunAt)
		}
	}
	// A queued message that wakes up is sent without asking the limiter again.
	before := len(srv.got())
	if err := e.svc.deliver(e.ctx, deliverJob{ChannelID: ch.ID, Event: KindProblem, Title: "woken", Reserved: true, Queued: start.UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	if len(srv.got()) != before+1 {
		t.Fatal("a reserved message was not sent")
	}

	// With one slot an hour the 26th message would wait more than a day.
	e2 := newEnv(t)
	e2.clock(start)
	e2.svc.RatePerHour = 1
	srv2 := newFake(t, 200)
	ch2 := e2.channel(ChannelInput{Kind: domain.ChannelGotify, Name: "g", Config: Config{URL: srv2.URL}, Secret: str("tok"), AllowLocal: true})
	var perm error
	for i := 0; i < 30; i++ {
		if err := e2.svc.deliver(e2.ctx, deliverJob{ChannelID: ch2.ID, Event: KindProblem, Title: fmt.Sprintf("m%d", i)}); err != nil {
			perm = err
			if i != 25 {
				t.Fatalf("dropped at %d, want 25", i)
			}
			break
		}
	}
	var pe interface{ Unwrap() error }
	if perm == nil || !errors.As(perm, &pe) || !strings.Contains(perm.Error(), "more than a day") {
		t.Fatalf("over the age cap: %v", perm)
	}
	_ = jobs.Permanent
	// The dropped message gave its slot back: 25 are held, not 26.
	if n := len(e2.svc.rate[ch2.ID]); n != 25 {
		t.Fatalf("slots held: %d", n)
	}
}

// ── addresses ────────────────────────────────────────────────────────────

func TestCheckURLNeedsHTTPSAwayFromTheLocalNetwork(t *testing.T) {
	for _, tc := range []struct {
		url   string
		local bool
		ok    bool
	}{
		{"https://ntfy.example", false, true},
		{"https://ntfy.example", true, true},
		{"http://ntfy.example", false, false},
		{"http://8.8.8.8", true, false},  // public: never in clear
		{"http://8.8.8.8", false, false}, // public
		{"http://192.168.1.5:8080", false, false},
		{"http://192.168.1.5:8080", true, true},
		{"http://127.0.0.1:9", true, true},
		{"http://[fe80::1]:9", true, false}, // link-local is never allowed
		{"http://169.254.169.254", true, false},
	} {
		_, err := CheckURL(tc.url, tc.local)
		if (err == nil) != tc.ok {
			t.Errorf("CheckURL(%q, %v): %v", tc.url, tc.local, err)
		}
	}
	e := newEnv(t)
	for _, local := range []bool{false, true} {
		in := ntfyIn("http://8.8.8.8", "")
		in.AllowLocal = local
		if _, err := e.svc.SaveChannel(e.ctx, "", in); !errors.Is(err, ErrBadInput) {
			t.Errorf("a public http address was saved (local %v): %v", local, err)
		}
	}
	in := ntfyIn("http://ntfy.example", "")
	in.AllowLocal = false
	if _, err := e.svc.SaveChannel(e.ctx, "", in); !errors.Is(err, ErrBadInput) {
		t.Errorf("http without the local network: %v", err)
	}
	// A name that resolves to the local network is fine with the override.
	in = ntfyIn("http://localhost:8080", "")
	in.AllowLocal = true
	if _, err := e.svc.SaveChannel(e.ctx, "", in); err != nil {
		t.Errorf("localhost with the override: %v", err)
	}
}

func TestNAT64LocalUseAndCloudServices(t *testing.T) {
	for _, tc := range []struct {
		ip    string
		local bool
		ok    bool
	}{
		// 64:ff9b:1:: followed by the IPv4 address in bytes 6, 7, 9, 10.
		{"64:ff9b:1:a9fe:a9:fe00::", true, false}, // 169.254.169.254
		{"64:ff9b:1:a9fe:a9:fe00::", false, false},
		{"64:ff9b:1:808:8:800::", false, true},  // 8.8.8.8, public
		{"64:ff9b:1:a00:0:100::", false, false}, // 10.0.0.1, local
		{"64:ff9b:1:a00:0:100::", true, true},   // 10.0.0.1, local allowed
		{"168.63.129.16", true, false},
		{"168.63.129.16", false, false},
		{"100.100.100.200", true, false},
		{"192.0.0.192", true, false},
		{"::ffff:168.63.129.16", true, false},
	} {
		err := CheckIP(netip.MustParseAddr(tc.ip), tc.local)
		if (err == nil) != tc.ok {
			t.Errorf("CheckIP(%s, %v): %v", tc.ip, tc.local, err)
		}
	}
}

// ── what goes to shared channels ─────────────────────────────────────────

func TestAdminKindsNeverReachSharedChannels(t *testing.T) {
	e := newEnv(t)
	personal, shared := newFake(t, 200), newFake(t, 200)
	nc := e.channel(ntfyIn(personal.URL, ""))
	e.channel(ChannelInput{Kind: domain.ChannelGotify, Name: "g", Config: Config{URL: shared.URL}, Secret: str("tok"), AllowLocal: true})
	root := e.user("root", domain.RoleOwner, true)
	user := e.user("user", domain.RoleUser, true)
	e.prefs(root, "", "root", map[string][]string{KindAdminRequest: {nc.ID}, KindAdminIssue: {nc.ID}, KindAdminLibrary: {nc.ID}})
	e.start()
	for _, k := range []string{KindAdminRequest, KindAdminIssue, KindAdminLibrary} {
		e.svc.ToAdminsKind(e.ctx, k, "Someone wrote: "+k, "free text from a person", "")
	}
	waitFor(t, "personal alerts", func() bool { return len(personal.got()) >= 3 })
	time.Sleep(300 * time.Millisecond)
	if n := len(shared.got()); n != 0 {
		t.Fatalf("a shared channel got %d admin-only alerts", n)
	}
	if n := len(personal.got()); n != 3 {
		t.Fatalf("personal channel: %d", n)
	}
	// A server fault still does.
	e.svc.ToAdmins(e.ctx, "Disk is full", "99%", "")
	waitFor(t, "shared problem", func() bool { return len(shared.got()) == 1 })

	// A shared channel cannot be set to carry them, and a person who is not an admin cannot route them.
	for _, k := range []string{KindAdminRequest, KindAdminIssue, KindAdminLibrary} {
		in := ChannelInput{Kind: domain.ChannelGotify, Name: "g2", Config: Config{URL: shared.URL}, Secret: str("tok"), AllowLocal: true, Events: []string{k}}
		if _, err := e.svc.SaveChannel(e.ctx, "", in); !errors.Is(err, ErrBadInput) {
			t.Errorf("shared channel set to carry %s: %v", k, err)
		}
		if _, err := e.svc.SavePrefs(e.ctx, user, Prefs{Routes: map[string][]string{k: {nc.ID}}}); !errors.Is(err, ErrBadInput) {
			t.Errorf("a plain user routed %s: %v", k, err)
		}
	}

	// A person who stopped being an admin after it was queued hears nothing.
	demoted := *root
	demoted.Role = domain.RoleUser
	if err := e.store.Users().Update(e.ctx, &demoted); err != nil {
		t.Fatal(err)
	}
	before := len(personal.got())
	if err := e.svc.deliver(e.ctx, deliverJob{ChannelID: nc.ID, UserID: root.ID, Event: KindAdminIssue, Title: "late"}); err != nil {
		t.Fatal(err)
	}
	if len(personal.got()) != before {
		t.Fatal("a former admin got an admin-only alert")
	}
}

func TestEscapeDiscordDefusesMarkdown(t *testing.T) {
	in := "[click here](https://evil.example/x) <https://evil.example> # Heading\n-# small\n- item @everyone https://evil.example"
	out := escapeDiscord(in)
	if strings.Contains(out, "://") {
		t.Errorf("a link survives: %q", out)
	}
	if strings.Contains(out, "@everyone") {
		t.Errorf("a ping survives: %q", out)
	}
	for _, c := range []string{"[", "]", "(", ")", "<", "#", "-"} {
		for i := 0; i < len(out); i++ {
			if string(out[i]) == c && (i == 0 || out[i-1] != '\\') {
				t.Errorf("%q is not escaped at %d in %q", c, i, out)
			}
		}
	}
}

// ── verifying an e-mail address ──────────────────────────────────────────

var codeRe = regexp.MustCompile(`\b(\d{6})\b`)

func codeFrom(t *testing.T, f *smtpFake, n int) string {
	t.Helper()
	msgs := f.messages()
	if len(msgs) < n {
		t.Fatalf("%d mails, want %d", len(msgs), n)
	}
	_, plain, _ := parts(t, msgs[n-1].Data)
	m := codeRe.FindString(plain)
	if m == "" {
		t.Fatalf("no code in %q", plain)
	}
	return m
}

func wrongCode(code string) string {
	if code == "000000" {
		return "000001"
	}
	return "000000"
}

func TestUnverifiedAddressGetsNothing(t *testing.T) {
	e := newEnv(t)
	f, clientTLS := newSMTP(t, false, true)
	e.svc.TLS = clientTLS
	mc := e.channel(mailInput(f, "starttls"))
	alice := e.user("alice", domain.RoleUser, true)
	e.prefs(alice, "a@example.com", "", map[string][]string{KindAnnouncement: {mc.ID}})
	e.start()

	// Announcements, and the channel's test message, wait for the address to be verified.
	if err := e.svc.Send(e.ctx, alice.ID, KindAnnouncement, "Hello", "", ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond)
	if n := len(f.messages()); n != 0 {
		t.Fatalf("%d mails to an unverified address", n)
	}
	if err := e.svc.TestChannel(e.ctx, mc.ID, alice); !errors.Is(err, ErrBadInput) {
		t.Fatalf("test to an unverified address: %v", err)
	}
	v, _ := e.svc.LoadPrefs(e.ctx, alice)
	if v.EmailVerified || v.VerificationPending {
		t.Fatalf("view: %+v", v)
	}

	// The code is the one mail it gets. It is stored only as a hash.
	if err := e.svc.SendVerification(e.ctx, alice); err != nil {
		t.Fatal(err)
	}
	code := codeFrom(t, f, 1)
	p, _ := e.store.Channels().Prefs(e.ctx, alice.ID)
	if len(p.VerifyHash) != 64 || strings.Contains(p.VerifyHash, code) || p.VerifyHash == code {
		t.Fatalf("stored code: %q", p.VerifyHash)
	}
	if v, _ := e.svc.LoadPrefs(e.ctx, alice); !v.VerificationPending {
		t.Fatal("no pending code shown")
	}
	if err := e.svc.ConfirmVerification(e.ctx, alice, wrongCode(code)); !errors.Is(err, ErrBadInput) {
		t.Fatalf("wrong code: %v", err)
	}
	if err := e.svc.ConfirmVerification(e.ctx, alice, code); err != nil {
		t.Fatal(err)
	}
	if v, _ := e.svc.LoadPrefs(e.ctx, alice); !v.EmailVerified || v.VerificationPending {
		t.Fatalf("after verifying: %+v", v)
	}
	if p, _ := e.store.Channels().Prefs(e.ctx, alice.ID); p.VerifyHash != "" {
		t.Fatal("the code hash was kept after use")
	}
	if err := e.svc.Send(e.ctx, alice.ID, KindAnnouncement, "Hello again", "", ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "mail after verifying", func() bool { return len(f.messages()) == 2 })

	// Saving again with the same address keeps it verified; a changed one does not.
	e.prefs(alice, "a@example.com", "", map[string][]string{KindAnnouncement: {mc.ID}})
	if v, _ := e.svc.LoadPrefs(e.ctx, alice); !v.EmailVerified {
		t.Fatal("saving the same address cleared the verification")
	}
	e.prefs(alice, "other@example.com", "", map[string][]string{KindAnnouncement: {mc.ID}})
	if v, _ := e.svc.LoadPrefs(e.ctx, alice); v.EmailVerified {
		t.Fatal("a changed address stayed verified")
	}
	if err := e.svc.Send(e.ctx, alice.ID, KindAnnouncement, "Third", "", ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond)
	if n := len(f.messages()); n != 2 {
		t.Fatalf("mail to the new, unverified address: %d", n)
	}
	// Clearing and entering the old address again starts over too.
	e.prefs(alice, "", "", nil)
	e.prefs(alice, "a@example.com", "", nil)
	if v, _ := e.svc.LoadPrefs(e.ctx, alice); v.EmailVerified {
		t.Fatal("an address typed in again stayed verified")
	}
}

func TestVerificationCodeRules(t *testing.T) {
	e := newEnv(t)
	f, clientTLS := newSMTP(t, false, true)
	e.svc.TLS = clientTLS
	e.channel(mailInput(f, "starttls"))
	clk := e.clock(time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC))
	alice := e.user("alice", domain.RoleUser, true)

	if err := e.svc.SendVerification(e.ctx, alice); !errors.Is(err, ErrBadInput) {
		t.Fatalf("no address saved: %v", err)
	}
	e.prefs(alice, "a@example.com", "", nil)

	// Five wrong tries use the code up, even the right one then fails.
	if err := e.svc.SendVerification(e.ctx, alice); err != nil {
		t.Fatal(err)
	}
	code := codeFrom(t, f, 1)
	for i := 0; i < maxCodeTries; i++ {
		if err := e.svc.ConfirmVerification(e.ctx, alice, wrongCode(code)); !errors.Is(err, ErrBadInput) {
			t.Fatalf("wrong code %d: %v", i, err)
		}
	}
	if err := e.svc.ConfirmVerification(e.ctx, alice, code); !errors.Is(err, ErrBadInput) {
		t.Fatalf("the right code after too many tries: %v", err)
	}

	// An expired code does not work.
	if err := e.svc.SendVerification(e.ctx, alice); err != nil {
		t.Fatal(err)
	}
	code = codeFrom(t, f, 2)
	clk.advance(codeLife + time.Minute)
	if err := e.svc.ConfirmVerification(e.ctx, alice, code); !errors.Is(err, ErrBadInput) {
		t.Fatalf("expired code: %v", err)
	}
	if v, _ := e.svc.LoadPrefs(e.ctx, alice); v.VerificationPending {
		t.Fatal("an expired code shows as pending")
	}

	// Three codes within a day are fine (the first two are a day old by now).
	for i := 0; i < maxCodesPerDay; i++ {
		if err := e.svc.SendVerification(e.ctx, alice); err != nil {
			t.Fatalf("code %d of the day: %v", i+1, err)
		}
	}
	// The fourth is refused, and changing the address does not reset it.
	if err := e.svc.SendVerification(e.ctx, alice); !errors.Is(err, ErrBadInput) {
		t.Fatalf("a fourth code in a day: %v", err)
	}
	e.prefs(alice, "b@example.com", "", nil)
	if err := e.svc.SendVerification(e.ctx, alice); !errors.Is(err, ErrBadInput) {
		t.Fatalf("a changed address bought another code: %v", err)
	}
	if n := len(f.messages()); n != 5 {
		t.Fatalf("mails: %d", n)
	}
	clk.advance(25 * time.Hour)
	if err := e.svc.SendVerification(e.ctx, alice); err != nil {
		t.Fatalf("a day later: %v", err)
	}
	// A code for one address does not verify another.
	code = codeFrom(t, f, 6)
	e.prefs(alice, "c@example.com", "", nil)
	if err := e.svc.ConfirmVerification(e.ctx, alice, code); !errors.Is(err, ErrBadInput) {
		t.Fatalf("a code outlived an address change: %v", err)
	}
}

// ── watching now ─────────────────────────────────────────────────────────

func TestWatchingNowMeansRecentProgress(t *testing.T) {
	e := newEnv(t)
	bob := e.user("bob", domain.RoleUser, true)   // playing, progress a minute ago
	dan := e.user("dan", domain.RoleUser, true)   // play left open, last progress 20 minutes ago
	erin := e.user("erin", domain.RoleUser, true) // progress a minute ago, play closed
	fred := e.user("fred", domain.RoleUser, true) // play open, never reported progress
	e.user("gina", domain.RoleUser, true)         // nothing
	it := e.item("Film")
	now := db.Now()
	play := func(u *domain.User, progress time.Time, closed bool) {
		v := &domain.Version{ID: db.NewID(), ItemID: it.ID, VersionKey: "k" + u.ID, CreatedAt: now}
		if err := e.store.Media().InsertVersion(e.ctx, v); err != nil {
			t.Fatal(err)
		}
		p := &domain.Play{UserID: u.ID, ItemID: it.ID, VersionID: v.ID, Method: "direct", Client: "t"}
		if err := e.store.Playback().StartPlay(e.ctx, p); err != nil {
			t.Fatal(err)
		}
		if !progress.IsZero() {
			if err := e.store.UserData().Upsert(e.ctx, &domain.UserItemData{UserID: u.ID, ItemID: it.ID, PositionMs: 1, LastPlayedAt: &progress, UpdatedAt: progress}); err != nil {
				t.Fatal(err)
			}
		}
		if closed {
			end := int64(1)
			if err := e.store.Playback().StopPlay(e.ctx, p.ID, u.ID, db.Now(), &end, "t"); err != nil {
				t.Fatal(err)
			}
		}
	}
	play(bob, now.Add(-time.Minute), false)
	play(dan, now.Add(-20*time.Minute), false)
	play(erin, now.Add(-time.Minute), true)
	play(fred, time.Time{}, false)
	_, watching, err := e.svc.recipients(e.ctx, AudienceAll, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(watching) != 1 || !watching[bob.ID] {
		t.Fatalf("watching: %v", watching)
	}
	all, _, _ := e.svc.recipients(e.ctx, AudienceWatching, nil)
	if len(all) != 1 || all[0] != bob.ID {
		t.Fatalf("the watching audience: %v", all)
	}
}
