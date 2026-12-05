-- Single sign-on with OpenID Connect: the providers an admin added, and the
-- identities (issuer and subject) people linked to their accounts. Accounts
-- are never matched by e-mail.

-- +goose Up
CREATE TABLE oidc_providers (
  id           TEXT PRIMARY KEY,
  name         TEXT NOT NULL,             -- the sign-in button's label
  issuer       TEXT NOT NULL,
  client_id    TEXT NOT NULL,
  secret_enc   TEXT NOT NULL DEFAULT '',  -- the client secret (encrypted)
  scopes       TEXT NOT NULL DEFAULT 'openid profile email',
  -- Endpoints from the issuer's discovery document, fixed when the admin
  -- saved the provider: the secret goes only to the token endpoint seen then.
  auth_url     TEXT NOT NULL,
  token_url    TEXT NOT NULL,
  jwks_url     TEXT NOT NULL,
  algorithms   TEXT NOT NULL DEFAULT '[]', -- JSON array: signing algorithms accepted
  enabled      INTEGER NOT NULL DEFAULT 1,
  allow_create INTEGER NOT NULL DEFAULT 0, -- new people get an account at first sign-in
  allow_admin  INTEGER NOT NULL DEFAULT 0, -- a group may map to admin (the owner decides)
  enforces_2fa INTEGER NOT NULL DEFAULT 0, -- its tokens may stand for the second factor (the owner decides)
  mfa_acr      TEXT NOT NULL DEFAULT '',  -- acr values that also prove a second factor (space-separated)
  mapping      TEXT NOT NULL DEFAULT '{}', -- JSON: group claim, rules, defaults
  created_at   INTEGER NOT NULL,
  updated_at   INTEGER NOT NULL
);

CREATE TABLE user_oidc_identities (
  id            TEXT PRIMARY KEY,
  user_id       TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  provider_id   TEXT NOT NULL REFERENCES oidc_providers (id) ON DELETE CASCADE,
  issuer        TEXT NOT NULL,
  subject       TEXT NOT NULL,
  label         TEXT NOT NULL DEFAULT '', -- who it is at the provider, for the account page
  created_at    INTEGER NOT NULL,
  last_login_at INTEGER,
  UNIQUE (provider_id, subject),
  UNIQUE (user_id, provider_id)
);

-- +goose Down
DROP TABLE user_oidc_identities;
DROP TABLE oidc_providers;
