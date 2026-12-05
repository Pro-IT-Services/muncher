package postgres

import (
	"context"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/postgres/gen"
	"muncher/internal/domain"
)

func (x repos) OIDC() db.OIDCRepo  { return oidcRepo(x) }
func (s *Store) OIDC() db.OIDCRepo { return s.rp().OIDC() }

type oidcRepo repos

func toOIDCProvider(p gen.OidcProvider) *domain.OIDCProvider {
	return &domain.OIDCProvider{
		ID: p.ID.String(), Name: p.Name, Issuer: p.Issuer, ClientID: p.ClientID, SecretEnc: p.SecretEnc,
		Scopes: p.Scopes, AuthURL: p.AuthUrl, TokenURL: p.TokenUrl, JWKSURL: p.JwksUrl, Algorithms: p.Algorithms,
		Enabled: p.Enabled, AllowCreate: p.AllowCreate, AllowAdmin: p.AllowAdmin, Enforces2FA: p.Enforces2fa, MFAACR: p.MfaAcr,
		Mapping: p.Mapping, CreatedAt: db.FromMillis(p.CreatedAt), UpdatedAt: db.FromMillis(p.UpdatedAt),
	}
}

func toOIDCIdentity(i gen.UserOidcIdentity) *domain.OIDCIdentity {
	return &domain.OIDCIdentity{ID: i.ID.String(), UserID: i.UserID.String(), ProviderID: i.ProviderID.String(),
		Issuer: i.Issuer, Subject: i.Subject, Label: i.Label, CreatedAt: db.FromMillis(i.CreatedAt),
		LastLoginAt: tptr(i.LastLoginAt)}
}

func (x oidcRepo) ListProviders(ctx context.Context) ([]*domain.OIDCProvider, error) {
	rows, err := x.q.ListOIDCProviders(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.OIDCProvider, len(rows))
	for i, p := range rows {
		out[i] = toOIDCProvider(p)
	}
	return out, nil
}

func (x oidcRepo) GetProvider(ctx context.Context, id string) (*domain.OIDCProvider, error) {
	uid, ok := pid(id)
	if !ok {
		return nil, db.ErrNotFound
	}
	p, err := x.q.GetOIDCProvider(ctx, uid)
	if err != nil {
		return nil, mapErr(err)
	}
	return toOIDCProvider(p), nil
}

func (x oidcRepo) InsertProvider(ctx context.Context, p *domain.OIDCProvider) error {
	if p.ID == "" {
		p.ID = db.NewID()
	}
	uid, err := mustID(p.ID)
	if err != nil {
		return err
	}
	return mapErr(x.q.InsertOIDCProvider(ctx, gen.InsertOIDCProviderParams{
		ID: uid, Name: p.Name, Issuer: p.Issuer, ClientID: p.ClientID, SecretEnc: p.SecretEnc, Scopes: p.Scopes,
		AuthUrl: p.AuthURL, TokenUrl: p.TokenURL, JwksUrl: p.JWKSURL, Algorithms: jsonOr(p.Algorithms, "[]"),
		Enabled: p.Enabled, AllowCreate: p.AllowCreate, AllowAdmin: p.AllowAdmin, Enforces2fa: p.Enforces2FA, MfaAcr: p.MFAACR,
		Mapping: jsonOr(p.Mapping, "{}"), CreatedAt: db.Millis(p.CreatedAt), UpdatedAt: db.Millis(p.UpdatedAt),
	}))
}

func (x oidcRepo) UpdateProvider(ctx context.Context, p *domain.OIDCProvider) error {
	uid, ok := pid(p.ID)
	if !ok {
		return db.ErrNotFound
	}
	n, err := x.q.UpdateOIDCProvider(ctx, gen.UpdateOIDCProviderParams{
		Name: p.Name, Issuer: p.Issuer, ClientID: p.ClientID, SecretEnc: p.SecretEnc, Scopes: p.Scopes,
		AuthUrl: p.AuthURL, TokenUrl: p.TokenURL, JwksUrl: p.JWKSURL, Algorithms: jsonOr(p.Algorithms, "[]"),
		Enabled: p.Enabled, AllowCreate: p.AllowCreate, AllowAdmin: p.AllowAdmin, Enforces2fa: p.Enforces2FA, MfaAcr: p.MFAACR,
		Mapping: jsonOr(p.Mapping, "{}"), UpdatedAt: db.Millis(p.UpdatedAt), ID: uid,
	})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x oidcRepo) DeleteProvider(ctx context.Context, id string) error {
	uid, ok := pid(id)
	if !ok {
		return db.ErrNotFound
	}
	n, err := x.q.DeleteOIDCProvider(ctx, uid)
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x oidcRepo) GetIdentity(ctx context.Context, providerID, issuer, subject string) (*domain.OIDCIdentity, error) {
	uid, ok := pid(providerID)
	if !ok {
		return nil, db.ErrNotFound
	}
	i, err := x.q.GetOIDCIdentity(ctx, gen.GetOIDCIdentityParams{ProviderID: uid, Issuer: issuer, Subject: subject})
	if err != nil {
		return nil, mapErr(err)
	}
	return toOIDCIdentity(i), nil
}

func (x oidcRepo) ListIdentities(ctx context.Context, userID string) ([]*domain.OIDCIdentity, error) {
	uid, ok := pid(userID)
	if !ok {
		return []*domain.OIDCIdentity{}, nil
	}
	rows, err := x.q.ListUserOIDCIdentities(ctx, uid)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*domain.OIDCIdentity, len(rows))
	for i, r := range rows {
		out[i] = toOIDCIdentity(r)
	}
	return out, nil
}

func (x oidcRepo) InsertIdentity(ctx context.Context, i *domain.OIDCIdentity) error {
	if i.ID == "" {
		i.ID = db.NewID()
	}
	id, err := mustID(i.ID)
	if err != nil {
		return err
	}
	user, err := mustID(i.UserID)
	if err != nil {
		return err
	}
	prov, err := mustID(i.ProviderID)
	if err != nil {
		return err
	}
	return mapErr(x.q.InsertOIDCIdentity(ctx, gen.InsertOIDCIdentityParams{
		ID: id, UserID: user, ProviderID: prov, Issuer: i.Issuer, Subject: i.Subject, Label: i.Label,
		CreatedAt: db.Millis(i.CreatedAt), LastLoginAt: optMs(i.LastLoginAt),
	}))
}

func (x oidcRepo) TouchIdentity(ctx context.Context, id string, at time.Time) error {
	uid, ok := pid(id)
	if !ok {
		return nil
	}
	return mapErr(x.q.TouchOIDCIdentity(ctx, gen.TouchOIDCIdentityParams{LastLoginAt: msPtr(at), ID: uid}))
}

func (x oidcRepo) DeleteIdentity(ctx context.Context, id, userID string) error {
	iid, ok1 := pid(id)
	uid, ok2 := pid(userID)
	if !ok1 || !ok2 {
		return db.ErrNotFound
	}
	n, err := x.q.DeleteOIDCIdentity(ctx, gen.DeleteOIDCIdentityParams{ID: iid, UserID: uid})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x oidcRepo) DeleteProviderIdentities(ctx context.Context, providerID string) (int64, error) {
	uid, ok := pid(providerID)
	if !ok {
		return 0, nil
	}
	n, err := x.q.DeleteProviderOIDCIdentities(ctx, uid)
	return n, mapErr(err)
}

func (x oidcRepo) DeleteUserIdentities(ctx context.Context, userID string) (int64, error) {
	uid, ok := pid(userID)
	if !ok {
		return 0, nil
	}
	n, err := x.q.DeleteUserOIDCIdentities(ctx, uid)
	return n, mapErr(err)
}
