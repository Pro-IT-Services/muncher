package auth

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"muncher/internal/db"
)

func TestNewAppPassword(t *testing.T) {
	shape := regexp.MustCompile(`^[a-km-np-z2-9]{4}(-[a-km-np-z2-9]{4}){5}$`)
	seen := map[string]bool{}
	for range 200 {
		p := NewAppPassword()
		if !shape.MatchString(p) || seen[p] {
			t.Fatalf("app password %q", p)
		}
		seen[p] = true
	}
	p := NewAppPassword()
	for _, typed := range []string{p, strings.ToUpper(p), strings.ReplaceAll(p, "-", ""), strings.ReplaceAll(p, "-", " ")} {
		if normalizeAppPassword(typed) != p {
			t.Errorf("%q does not read as %q", typed, p)
		}
	}
	for _, bad := range []string{"", p[:20], p + "a", strings.Repeat("a", 100)} {
		if normalizeAppPassword(bad) != "" {
			t.Errorf("%q accepted", bad)
		}
	}
}

// App passwords open OPDS (the password) and KOReader sync (its MD5) and
// nothing else; they can be revoked, and both kinds of sign-in are limited.
func TestAppPasswords(t *testing.T) {
	ctx := context.Background()
	svc, store := newTestService(t)
	u := createUser(t, store, "Reader", "a good long phrase")
	if _, _, err := svc.CreateAppPassword(ctx, u, "  ", "10.0.0.1"); !errors.Is(err, ErrAppPasswordName) {
		t.Fatalf("empty name: %v", err)
	}
	raw, p, err := svc.CreateAppPassword(ctx, u, "Kobo", "10.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if p.Hash == raw || strings.Contains(p.Hash+p.KOSyncHash, raw) || p.KOSyncHash == KOSyncKey(raw) {
		t.Fatal("the password or its MD5 is stored as it is")
	}
	if got, err := svc.CheckAppPassword(ctx, "reader", raw, "10.0.0.1"); err != nil || got.ID != u.ID {
		t.Fatalf("app password: %v", err)
	}
	if got, err := svc.CheckAppPassword(ctx, "reader", strings.ToUpper(strings.ReplaceAll(raw, "-", "")), "10.0.0.1"); err != nil || got.ID != u.ID {
		t.Fatalf("app password typed without dashes: %v", err)
	}
	if got, err := svc.CheckKOSyncKey(ctx, "Reader", strings.ToUpper(KOSyncKey(raw)), "10.0.0.1"); err != nil || got.ID != u.ID {
		t.Fatalf("KOReader key: %v", err)
	}
	// The account password is not an app password, and the other way round.
	if _, err := svc.CheckAppPassword(ctx, "reader", "a good long phrase", "10.0.0.1"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("account password as app password: %v", err)
	}
	if _, err := svc.CheckKOSyncKey(ctx, "reader", KOSyncKey("a good long phrase"), "10.0.0.1"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("account password's MD5 as KOReader key: %v", err)
	}
	if _, _, err := svc.Login(ctx, "reader", raw, "", DeviceInfo{}, "10.0.0.1"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("app password signed in normally: %v", err)
	}
	if _, err := svc.Authenticate(ctx, raw); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("app password as a session token: %v", err)
	}
	list, _ := store.AppPasswords().ListByUser(ctx, u.ID)
	if len(list) != 1 || list[0].LastUsedAt == nil || list[0].LastIP != "10.0.0.1" {
		t.Fatalf("last use not recorded: %+v", list)
	}

	// Revoking: only by its owner.
	other := createUser(t, store, "other", "another long phrase")
	if err := svc.RevokeAppPassword(ctx, other, other, p.ID, "10.0.0.1"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("someone else revoked it: %v", err)
	}
	if err := svc.RevokeAppPassword(ctx, u, u, p.ID, "10.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CheckAppPassword(ctx, "reader", raw, "10.0.0.2"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("revoked password works: %v", err)
	}
	// The failures are logged after the answer.
	var kinds map[string]bool
	for range 100 {
		acts, _ := store.Activity().List(ctx, 50)
		kinds = map[string]bool{}
		for _, a := range acts {
			kinds[a.Kind] = true
			if strings.Contains(a.Message+a.Data, raw) {
				t.Fatalf("the password is in the activity log: %s", a.Message)
			}
		}
		if kinds["auth.app_password_failed"] {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !kinds["auth.app_password_created"] || !kinds["auth.app_password_revoked"] || !kinds["auth.app_password_failed"] {
		t.Fatalf("activity: %v", kinds)
	}

	// Guessing is limited per address and account, and per account; a right
	// app password always passes.
	raw, _, _ = svc.CreateAppPassword(ctx, u, "KOReader", "10.0.0.1")
	for range 5 {
		_, _ = svc.CheckKOSyncKey(ctx, "reader", KOSyncKey("guess"), "10.0.0.3")
	}
	var rl *RateLimitedError
	if _, err := svc.CheckKOSyncKey(ctx, "reader", KOSyncKey("guess"), "10.0.0.3"); !errors.As(err, &rl) {
		t.Fatalf("guesser not limited: %v", err)
	}
	if _, err := svc.CheckKOSyncKey(ctx, "reader", KOSyncKey(raw), "10.0.0.3"); err != nil {
		t.Fatalf("the right key from the guesser's address: %v", err)
	}
	// Many readers at once behind one address (covers load in parallel).
	var wg sync.WaitGroup
	errs := make(chan error, 40)
	for range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.CheckAppPassword(ctx, "reader", raw, "10.0.0.6")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("a right password refused under load: %v", err)
		}
	}
	// Someone failing on purpose from many addresses cannot lock the reader out.
	for i := range 60 {
		_, _ = svc.CheckAppPassword(ctx, "reader", "nope", fmt.Sprintf("10.1.%d.%d", i/10, i%10))
	}
	if _, err := svc.CheckAppPassword(ctx, "reader", "nope", "10.0.0.5"); !errors.As(err, &rl) {
		t.Fatalf("guessing from many addresses not limited: %v", err)
	}
	if _, err := svc.CheckAppPassword(ctx, "reader", raw, "10.0.0.5"); err != nil {
		t.Fatalf("the right password after the account lockout: %v", err)
	}
	// Normal sign-in is not locked by it.
	if _, _, err := svc.Login(ctx, "reader", "a good long phrase", "", DeviceInfo{}, "10.0.0.5"); err != nil {
		t.Fatalf("normal sign-in after app-password guessing: %v", err)
	}
}

// An IPv6 /64 counts as one address; unknown names count as failures.
func TestAppPasswordLimitsIPv6(t *testing.T) {
	ctx := context.Background()
	svc, store := newTestService(t)
	createUser(t, store, "Reader", "a good long phrase")
	for i := range 5 {
		_, _ = svc.CheckAppPassword(ctx, "reader", "nope", fmt.Sprintf("2001:db8:1:2::%x", i+1))
	}
	var rl *RateLimitedError
	if _, err := svc.CheckAppPassword(ctx, "reader", "nope", "2001:db8:1:2:ffff::9"); !errors.As(err, &rl) {
		t.Fatalf("another address in the /64: %v", err)
	}
	if _, err := svc.CheckAppPassword(ctx, "reader", "nope", "2001:db8:1:3::1"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("another /64: %v", err)
	}
	for range 5 {
		_, _ = svc.CheckKOSyncKey(ctx, "nobody", KOSyncKey("x"), "192.0.2.7")
	}
	if _, err := svc.CheckKOSyncKey(ctx, "nobody", KOSyncKey("x"), "192.0.2.7"); !errors.As(err, &rl) {
		t.Fatalf("unknown name not limited: %v", err)
	}
	for in, want := range map[string]string{"2001:db8::1": "2001:db8::/64", "::ffff:192.0.2.1": "192.0.2.1",
		"192.0.2.1": "192.0.2.1", "junk": "junk"} {
		if got := limitAddr(in); got != want {
			t.Errorf("limitAddr(%q) = %q, want %q", in, got, want)
		}
	}
}
