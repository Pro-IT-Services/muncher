package db

import (
	"context"
	"time"

	"muncher/internal/domain"
)

// OIDCRepo stores single sign-on providers and the identities linked to
// accounts.
type OIDCRepo interface {
	ListProviders(ctx context.Context) ([]*domain.OIDCProvider, error)
	GetProvider(ctx context.Context, id string) (*domain.OIDCProvider, error)
	InsertProvider(ctx context.Context, p *domain.OIDCProvider) error
	// UpdateProvider stores every field but the creation time.
	UpdateProvider(ctx context.Context, p *domain.OIDCProvider) error
	// DeleteProvider removes a provider and the identities linked through it.
	DeleteProvider(ctx context.Context, id string) error
	// GetIdentity finds the identity a provider's issuer and subject name.
	GetIdentity(ctx context.Context, providerID, issuer, subject string) (*domain.OIDCIdentity, error)
	ListIdentities(ctx context.Context, userID string) ([]*domain.OIDCIdentity, error)
	// InsertIdentity gives ErrConflict when the subject is linked already,
	// or the account already has an identity at the provider.
	InsertIdentity(ctx context.Context, i *domain.OIDCIdentity) error
	TouchIdentity(ctx context.Context, id string, at time.Time) error
	// DeleteIdentity removes one of a user's identities.
	DeleteIdentity(ctx context.Context, id, userID string) error
	// DeleteProviderIdentities unlinks everyone from a provider.
	DeleteProviderIdentities(ctx context.Context, providerID string) (int64, error)
	// DeleteUserIdentities unlinks every identity of an account (its password
	// or second factor was reset).
	DeleteUserIdentities(ctx context.Context, userID string) (int64, error)
}
