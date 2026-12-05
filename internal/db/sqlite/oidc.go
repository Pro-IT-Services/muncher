package sqlite

import (
	"context"
	"time"

	"muncher/internal/db"
	"muncher/internal/db/sqlite/gen"
	"muncher/internal/domain"
)

func (x repos) OIDC() db.OIDCRepo  { return oidcRepo(x) }
func (s *Store) OIDC() db.OIDCRepo { return s.rp().OIDC() }

type oidcRepo repos

func toOIDCProvider(p gen.OidcProvider) *domain.OIDCProvider {
	return &domain.OIDCProvider{
		ID: p.ID, Name: p.Name, Issuer: p.Issuer, ClientID: p.ClientID, SecretEnc: p.SecretEnc, Scopes: p.Scopes,
		AuthURL: p.AuthUrl, TokenURL: p.TokenUrl, JWKSURL: p.JwksUrl, Algorithms: p.Algorithms,
		Enabled: p.Enabled != 0, AllowCreate: p.AllowCreate != 0, AllowAdmin: p.AllowAdmin != 0,
		Enforces2FA: p.Enforces2fa != 0, MFAACR: p.MfaAcr, Mapping: p.Mapping,
		CreatedAt: db.FromMillis(p.CreatedAt), UpdatedAt: db.FromMillis(p.UpdatedAt),
	}
}

func toOIDCIdentity(i gen.UserOidcIdentity) *domain.OIDCIdentity {
	return &domain.OIDCIdentity{ID: i.ID, UserID: i.UserID, ProviderID: i.ProviderID, Issuer: i.Issuer,
		Subject: i.Subject, Label: i.Label, CreatedAt: db.FromMillis(i.CreatedAt), LastLoginAt: tptr(i.LastLoginAt)}
}

func (x oidcRepo) ListProviders(ctx context.Context) ([]*domain.OIDCProvider, error) {
	rows, err := x.r.ListOIDCProviders(ctx)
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
	p, err := x.r.GetOIDCProvider(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return toOIDCProvider(p), nil
}

func (x oidcRepo) InsertProvider(ctx context.Context, p *domain.OIDCProvider) error {
	if p.ID == "" {
		p.ID = db.NewID()
	}
	return mapErr(x.w.InsertOIDCProvider(ctx, gen.InsertOIDCProviderParams{
		ID: p.ID, Name: p.Name, Issuer: p.Issuer, ClientID: p.ClientID, SecretEnc: p.SecretEnc, Scopes: p.Scopes,
		AuthUrl: p.AuthURL, TokenUrl: p.TokenURL, JwksUrl: p.JWKSURL, Algorithms: jsonOr(p.Algorithms, "[]"),
		Enabled: b2i(p.Enabled), AllowCreate: b2i(p.AllowCreate), AllowAdmin: b2i(p.AllowAdmin),
		Enforces2fa: b2i(p.Enforces2FA), MfaAcr: p.MFAACR, Mapping: jsonOr(p.Mapping, "{}"),
		CreatedAt: db.Millis(p.CreatedAt), UpdatedAt: db.Millis(p.UpdatedAt),
	}))
}

func (x oidcRepo) UpdateProvider(ctx context.Context, p *domain.OIDCProvider) error {
	n, err := x.w.UpdateOIDCProvider(ctx, gen.UpdateOIDCProviderParams{
		Name: p.Name, Issuer: p.Issuer, ClientID: p.ClientID, SecretEnc: p.SecretEnc, Scopes: p.Scopes,
		AuthUrl: p.AuthURL, TokenUrl: p.TokenURL, JwksUrl: p.JWKSURL, Algorithms: jsonOr(p.Algorithms, "[]"),
		Enabled: b2i(p.Enabled), AllowCreate: b2i(p.AllowCreate), AllowAdmin: b2i(p.AllowAdmin),
		Enforces2fa: b2i(p.Enforces2FA), MfaAcr: p.MFAACR, Mapping: jsonOr(p.Mapping, "{}"), UpdatedAt: db.Millis(p.UpdatedAt), ID: p.ID,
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
	n, err := x.w.DeleteOIDCProvider(ctx, id)
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x oidcRepo) GetIdentity(ctx context.Context, providerID, issuer, subject string) (*domain.OIDCIdentity, error) {
	i, err := x.r.GetOIDCIdentity(ctx, gen.GetOIDCIdentityParams{ProviderID: providerID, Issuer: issuer, Subject: subject})
	if err != nil {
		return nil, mapErr(err)
	}
	return toOIDCIdentity(i), nil
}

func (x oidcRepo) ListIdentities(ctx context.Context, userID string) ([]*domain.OIDCIdentity, error) {
	rows, err := x.r.ListUserOIDCIdentities(ctx, userID)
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
	return mapErr(x.w.InsertOIDCIdentity(ctx, gen.InsertOIDCIdentityParams{
		ID: i.ID, UserID: i.UserID, ProviderID: i.ProviderID, Issuer: i.Issuer, Subject: i.Subject, Label: i.Label,
		CreatedAt: db.Millis(i.CreatedAt), LastLoginAt: nms(i.LastLoginAt),
	}))
}

func (x oidcRepo) TouchIdentity(ctx context.Context, id string, at time.Time) error {
	return mapErr(x.w.TouchOIDCIdentity(ctx, gen.TouchOIDCIdentityParams{LastLoginAt: ms(at), ID: id}))
}

func (x oidcRepo) DeleteIdentity(ctx context.Context, id, userID string) error {
	n, err := x.w.DeleteOIDCIdentity(ctx, gen.DeleteOIDCIdentityParams{ID: id, UserID: userID})
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return db.ErrNotFound
	}
	return nil
}

func (x oidcRepo) DeleteProviderIdentities(ctx context.Context, providerID string) (int64, error) {
	n, err := x.w.DeleteProviderOIDCIdentities(ctx, providerID)
	return n, mapErr(err)
}

func (x oidcRepo) DeleteUserIdentities(ctx context.Context, userID string) (int64, error) {
	n, err := x.w.DeleteUserOIDCIdentities(ctx, userID)
	return n, mapErr(err)
}
