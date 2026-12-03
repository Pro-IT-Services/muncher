package auth

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite"
	"muncher/internal/domain"
)

func TestPasswordHashVerify(t *testing.T) {
	h, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("unexpected encoding %s", h)
	}
	if ok, err := VerifyPassword("correct horse", h); err != nil || !ok {
		t.Fatalf("verify correct: %v %v", ok, err)
	}
	if ok, _ := VerifyPassword("wrong horse", h); ok {
		t.Fatal("wrong password verified")
	}
	if _, err := VerifyPassword("x", "$argon2id$v=19$m=99999999,t=3,p=2$AAAA$AAAA"); err == nil {
		t.Fatal("absurd memory parameter accepted")
	}
}

func TestValidatePassword(t *testing.T) {
	for _, bad := range []string{"short", "Marko123", strings.Repeat("a", MaxPasswordBytes+1)} {
		if ValidatePassword(bad, "marko123") == nil {
			t.Errorf("accepted %q", bad[:min(len(bad), 20)])
		}
	}
	if err := ValidatePassword("a good long phrase", "marko"); err != nil {
		t.Fatal(err)
	}
}

func TestLimiterLocksAndExpires(t *testing.T) {
	l := NewLimiter()
	now := time.Unix(1_000_000, 0)
	l.now = func() time.Time { return now }
	for range 5 {
		l.Fail("1.2.3.4", "bob")
	}
	if ok, wait := l.Allow("1.2.3.4", "bob"); ok || wait <= 0 {
		t.Fatal("expected lockout")
	}
	if ok, _ := l.Allow("5.6.7.8", "bob"); !ok {
		t.Fatal("another address must not be locked")
	}
	now = now.Add(16 * time.Minute)
	if ok, _ := l.Allow("1.2.3.4", "bob"); !ok {
		t.Fatal("lockout should expire")
	}
}

func newTestService(t *testing.T) (*Service, db.Store) {
	t.Helper()
	s, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return NewService(s, slog.New(slog.NewTextHandler(io.Discard, nil))), s
}

func createUser(t *testing.T, s db.Store, name, pw string) *domain.User {
	t.Helper()
	h, err := HashPassword(pw)
	if err != nil {
		t.Fatal(err)
	}
	u := &domain.User{ID: db.NewID(), Username: name, PasswordHash: h, Role: domain.RoleOwner, CreatedAt: db.Now()}
	if err := s.Users().Create(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	return u
}

func TestLoginAuthenticateLogout(t *testing.T) {
	ctx := context.Background()
	svc, store := newTestService(t)
	createUser(t, store, "Marko", "a good long phrase")

	_, _, err := svc.Login(ctx, "marko", "wrong password", "", DeviceInfo{}, "10.0.0.1")
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password: %v", err)
	}
	_, _, err = svc.Login(ctx, "nobody", "whatever123", "", DeviceInfo{}, "10.0.0.1")
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("unknown user: %v", err)
	}

	dev := DeviceInfo{ID: "browser-1", Name: "Firefox", Client: "Muncher Web", Platform: "web"}
	raw1, p, err := svc.Login(ctx, "MARKO", "a good long phrase", "", dev, "10.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if p.User.Username != "Marko" || !strings.HasPrefix(raw1, TokenPrefix) {
		t.Fatalf("login result wrong: %+v %s", p.User, raw1)
	}
	got, err := svc.Authenticate(ctx, raw1)
	if err != nil || got.User.ID != p.User.ID {
		t.Fatalf("authenticate: %v", err)
	}

	// Signing in again on the same device replaces the old token.
	raw2, _, err := svc.Login(ctx, "marko", "a good long phrase", "", dev, "10.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(ctx, raw1); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("old token still valid: %v", err)
	}
	p2, err := svc.Authenticate(ctx, raw2)
	if err != nil {
		t.Fatal(err)
	}
	devices, _ := store.Devices().ListByUser(ctx, p.User.ID)
	if len(devices) != 1 {
		t.Fatalf("%d devices, want 1", len(devices))
	}

	if err := svc.Logout(ctx, p2); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(ctx, raw2); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("token valid after logout: %v", err)
	}
	for _, junk := range []string{"", "Bearer x", TokenPrefix + "short"} {
		if _, err := svc.Authenticate(ctx, junk); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("junk token %q: %v", junk, err)
		}
	}
}

func TestLoginRateLimited(t *testing.T) {
	ctx := context.Background()
	svc, store := newTestService(t)
	createUser(t, store, "bob", "a good long phrase")
	for range 5 {
		_, _, _ = svc.Login(ctx, "bob", "nope nope", "", DeviceInfo{}, "10.0.0.2")
	}
	_, _, err := svc.Login(ctx, "bob", "a good long phrase", "", DeviceInfo{}, "10.0.0.2")
	var rl *RateLimitedError
	if !errors.As(err, &rl) {
		t.Fatalf("expected rate limit, got %v", err)
	}
}
