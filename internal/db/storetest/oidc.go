package storetest

import (
	"testing"
	"time"

	"muncher/internal/db"
	"muncher/internal/domain"
)

func testOIDC(t *testing.T, s db.Store) {
	alice := newUser("alice", domain.RoleUser)
	bob := newUser("bob", domain.RoleUser)
	must(t, s.Users().Create(ctx(), alice))
	must(t, s.Users().Create(ctx(), bob))

	now := db.Now()
	p := &domain.OIDCProvider{Name: "Office", Issuer: "https://id.example.com", ClientID: "muncher",
		SecretEnc: "enc:v1:x", Scopes: "openid profile", AuthURL: "https://id.example.com/auth",
		TokenURL: "https://id.example.com/token", JWKSURL: "https://id.example.com/jwks",
		Algorithms: `["RS256"]`, Enabled: true, AllowCreate: true, Mapping: `{"claim":"groups"}`,
		CreatedAt: now, UpdatedAt: now}
	must(t, s.OIDC().InsertProvider(ctx(), p))
	other := &domain.OIDCProvider{Name: "Other", Issuer: "https://other.example.com", ClientID: "m",
		AuthURL: "https://other.example.com/a", TokenURL: "https://other.example.com/t", JWKSURL: "https://other.example.com/k",
		CreatedAt: now.Add(time.Millisecond), UpdatedAt: now}
	must(t, s.OIDC().InsertProvider(ctx(), other))

	got, err := s.OIDC().GetProvider(ctx(), p.ID)
	must(t, err)
	if got.Name != "Office" || got.SecretEnc != "enc:v1:x" || !got.Enabled || !got.AllowCreate || got.AllowAdmin ||
		got.Enforces2FA || got.Algorithms != `["RS256"]` || got.TokenURL != p.TokenURL {
		t.Fatalf("provider = %+v", got)
	}
	got.Enforces2FA, got.MFAACR, got.Name, got.UpdatedAt = true, "gold", "Office SSO", now.Add(time.Second)
	must(t, s.OIDC().UpdateProvider(ctx(), got))
	list, err := s.OIDC().ListProviders(ctx())
	must(t, err)
	if len(list) != 2 || list[0].Name != "Office SSO" || !list[0].Enforces2FA || list[0].MFAACR != "gold" || list[1].Mapping != "{}" {
		t.Fatalf("providers = %+v", list)
	}
	wantErr(t, s.OIDC().UpdateProvider(ctx(), &domain.OIDCProvider{ID: db.NewID()}), db.ErrNotFound)
	wantErr(t, s.OIDC().UpdateProvider(ctx(), &domain.OIDCProvider{ID: "not-a-uuid"}), db.ErrNotFound)
	_, err = s.OIDC().GetProvider(ctx(), "not-a-uuid")
	wantErr(t, err, db.ErrNotFound)

	link := func(u *domain.User, prov *domain.OIDCProvider, sub string) error {
		return s.OIDC().InsertIdentity(ctx(), &domain.OIDCIdentity{UserID: u.ID, ProviderID: prov.ID,
			Issuer: prov.Issuer, Subject: sub, Label: u.Username + "@idp", CreatedAt: db.Now()})
	}
	must(t, link(alice, p, "sub-alice"))
	// One subject is one account, and an account has one identity per provider.
	wantErr(t, link(bob, p, "sub-alice"), db.ErrConflict)
	wantErr(t, link(alice, p, "sub-alice-2"), db.ErrConflict)
	// The same subject at another provider is somebody else.
	must(t, link(bob, other, "sub-alice"))

	id, err := s.OIDC().GetIdentity(ctx(), p.ID, p.Issuer, "sub-alice")
	must(t, err)
	if id.UserID != alice.ID || id.Label != "alice@idp" || id.LastLoginAt != nil {
		t.Fatalf("identity = %+v", id)
	}
	// Issuer and subject together: another issuer under the same provider does not match.
	_, err = s.OIDC().GetIdentity(ctx(), p.ID, "https://evil.example.com", "sub-alice")
	wantErr(t, err, db.ErrNotFound)
	_, err = s.OIDC().GetIdentity(ctx(), "not-a-uuid", p.Issuer, "sub-alice")
	wantErr(t, err, db.ErrNotFound)

	at := db.Now().Add(time.Minute)
	must(t, s.OIDC().TouchIdentity(ctx(), id.ID, at))
	ids, err := s.OIDC().ListIdentities(ctx(), alice.ID)
	must(t, err)
	if len(ids) != 1 || ids[0].LastLoginAt == nil || !ids[0].LastLoginAt.Equal(at) {
		t.Fatalf("alice's identities = %+v", ids)
	}

	// Only the owner of an identity removes it.
	wantErr(t, s.OIDC().DeleteIdentity(ctx(), id.ID, bob.ID), db.ErrNotFound)
	must(t, s.OIDC().DeleteIdentity(ctx(), id.ID, alice.ID))
	wantErr(t, s.OIDC().DeleteIdentity(ctx(), id.ID, alice.ID), db.ErrNotFound)

	must(t, link(alice, p, "sub-alice"))
	n, err := s.OIDC().DeleteProviderIdentities(ctx(), p.ID)
	must(t, err)
	if n != 1 {
		t.Fatalf("unlinked %d, want 1", n)
	}
	// A reset of an account's password unlinks all its identities, nobody else's.
	must(t, link(alice, p, "sub-alice"))
	must(t, link(alice, other, "sub-alice-other"))
	if n, err := s.OIDC().DeleteUserIdentities(ctx(), alice.ID); err != nil || n != 2 {
		t.Fatalf("unlinked %d of alice's (%v), want 2", n, err)
	}
	if ids, _ := s.OIDC().ListIdentities(ctx(), bob.ID); len(ids) != 1 {
		t.Fatalf("bob's identities = %+v", ids)
	}
	if n, err := s.OIDC().DeleteUserIdentities(ctx(), "not-a-uuid"); err != nil || n != 0 {
		t.Fatalf("unlink for a bad id: %d %v", n, err)
	}
	// Deleting a provider or an account removes its identities.
	must(t, link(alice, p, "sub-alice"))
	must(t, s.OIDC().DeleteProvider(ctx(), p.ID))
	wantErr(t, s.OIDC().DeleteProvider(ctx(), p.ID), db.ErrNotFound)
	if ids, _ := s.OIDC().ListIdentities(ctx(), alice.ID); len(ids) != 0 {
		t.Fatalf("identities left after the provider went: %+v", ids)
	}
	must(t, s.Users().Delete(ctx(), bob.ID))
	if ids, _ := s.OIDC().ListIdentities(ctx(), bob.ID); len(ids) != 0 {
		t.Fatalf("identities left after the account went: %+v", ids)
	}
}
