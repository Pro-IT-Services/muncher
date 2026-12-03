package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

func TestDeviceCodeFlow(t *testing.T) {
	s, store := newTestService(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	u := &domain.User{ID: db.NewID(), Username: "dad", PasswordHash: "x", Role: domain.RoleUser, CreatedAt: now, AllLibraries: true}
	if err := store.Users().Create(ctx, u); err != nil {
		t.Fatal(err)
	}

	// The approving session: the phone where dad is signed in.
	_, approver, err := s.Issue(ctx, u, DeviceInfo{ID: "phone"}, "192.0.2.9", "signed in")
	if err != nil {
		t.Fatal(err)
	}
	dc, code, err := s.StartDeviceCode(DeviceInfo{ID: "tv-1", Name: "Living room", Client: "Muncher TV"}, "192.0.2.5")
	if err != nil || len(code) != 8 {
		t.Fatalf("%v %q", err, code)
	}
	if _, _, err := s.PollDeviceCode(ctx, dc, "192.0.2.5"); !errors.Is(err, ErrAuthorizationPending) {
		t.Fatalf("before approval: %v", err)
	}
	if _, _, err := s.PollDeviceCode(ctx, dc, "192.0.2.5"); !errors.Is(err, ErrSlowDown) {
		t.Fatalf("polling too fast: %v", err)
	}
	// Typed sloppily: lower case, a space and a dash.
	dev, err := s.DecideDeviceCode(ctx, approver, " "+FormatUserCode(code[:4]+code[4:])+" ", true)
	if err != nil || dev.Name != "Living room" {
		t.Fatalf("approve: %v %+v", err, dev)
	}
	now = now.Add(PollInterval)
	raw, p, err := s.PollDeviceCode(ctx, dc, "192.0.2.5")
	if err != nil || p.User.ID != u.ID || raw == "" {
		t.Fatalf("after approval: %v", err)
	}
	if got, err := s.Authenticate(ctx, raw); err != nil || got.User.ID != u.ID {
		t.Fatalf("token: %v", err)
	}
	// One use only.
	now = now.Add(PollInterval)
	if _, _, err := s.PollDeviceCode(ctx, dc, "192.0.2.5"); !errors.Is(err, ErrExpiredCode) {
		t.Fatalf("second poll: %v", err)
	}

	// Declined and expired codes.
	dc2, code2, _ := s.StartDeviceCode(DeviceInfo{ID: "tv-2"}, "192.0.2.5")
	if _, err := s.DecideDeviceCode(ctx, approver, code2, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.PollDeviceCode(ctx, dc2, "192.0.2.5"); !errors.Is(err, ErrDeniedCode) {
		t.Fatalf("declined: %v", err)
	}
	dc3, _, _ := s.StartDeviceCode(DeviceInfo{ID: "tv-3"}, "192.0.2.5")
	now = now.Add(DeviceCodeTTL + time.Second)
	if _, _, err := s.PollDeviceCode(ctx, dc3, "192.0.2.5"); !errors.Is(err, ErrExpiredCode) {
		t.Fatalf("expired: %v", err)
	}

	// An approval made from a session revoked before the device polls (a
	// password change, sign-out) no longer counts.
	now = now.Add(-DeviceCodeTTL)
	dcR, codeR, _ := s.StartDeviceCode(DeviceInfo{ID: "tv-r"}, "192.0.2.5")
	if _, err := s.DecideDeviceCode(ctx, approver, codeR, true); err != nil {
		t.Fatal(err)
	}
	if err := store.Tokens().Revoke(ctx, approver.Token.ID, now); err != nil {
		t.Fatal(err)
	}
	now = now.Add(PollInterval)
	if _, _, err := s.PollDeviceCode(ctx, dcR, "192.0.2.5"); !errors.Is(err, ErrDeniedCode) {
		t.Fatalf("approval from a revoked session: %v", err)
	}
	now = now.Add(DeviceCodeTTL + time.Second)

	// Guessing is limited per user.
	for range maxWrongCodes {
		if _, err := s.LookupDeviceCode(u.ID, "BBBBBBBB"); !errors.Is(err, ErrUnknownCode) {
			t.Fatalf("wrong code: %v", err)
		}
	}
	_, code4, _ := s.StartDeviceCode(DeviceInfo{ID: "tv-4"}, "192.0.2.5")
	if _, err := s.LookupDeviceCode(u.ID, code4); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("after many wrong codes: %v", err)
	}
	// And how many may wait per address.
	for range maxPerIP {
		s.StartDeviceCode(DeviceInfo{}, "198.51.100.1")
	}
	if _, _, err := s.StartDeviceCode(DeviceInfo{}, "198.51.100.1"); !errors.Is(err, ErrTooManyCodes) {
		t.Fatalf("flood: %v", err)
	}
}
