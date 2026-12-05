package domain

import (
	"strings"
	"time"
)

// NoPassword is stored as the password hash of an account made by single
// sign-on: no password matches it, so the account signs in only through its
// provider until a password is set.
const NoPassword = "!sso"

// HasPassword reports whether u has a password it can sign in with.
func (u *User) HasPassword() bool { return strings.HasPrefix(u.PasswordHash, "$") }

// OIDCProvider is an OpenID Connect identity provider people may sign in
// with. Its endpoints come from the issuer's discovery document and are
// fixed when an admin saves it.
type OIDCProvider struct {
	ID          string
	Name        string // the sign-in button's label
	Issuer      string
	ClientID    string
	SecretEnc   string // the client secret, encrypted; never shown
	Scopes      string // space-separated, "openid" among them
	AuthURL     string
	TokenURL    string
	JWKSURL     string
	Algorithms  string // JSON array of the signing algorithms accepted
	Enabled     bool
	AllowCreate bool   // someone without an account gets one at first sign-in
	AllowAdmin  bool   // a group may map to the admin role (the owner decides)
	Enforces2FA bool   // the provider asks for a second factor itself (the owner decides)
	MFAACR      string // acr values that prove a second factor, space-separated
	Mapping     string // JSON: group claim, rules and defaults for new accounts
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// OIDCIdentity links an account to a person at a provider: the provider's
// issuer and its subject identifier for them.
type OIDCIdentity struct {
	ID          string
	UserID      string
	ProviderID  string
	Issuer      string
	Subject     string
	Label       string // who they are at the provider (a name), for display
	CreatedAt   time.Time
	LastLoginAt *time.Time
}
