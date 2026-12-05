-- Single sign-on with OpenID Connect: the providers an admin added, and the
-- identities (issuer and subject) people linked to their accounts. Accounts
-- are never matched by e-mail.

-- +goose Up
CREATE TABLE oidc_providers (
  id           uuid PRIMARY KEY,
  name         text NOT NULL,
  issuer       text NOT NULL,
  client_id    text NOT NULL,
  secret_enc   text NOT NULL DEFAULT '',
  scopes       text NOT NULL DEFAULT 'openid profile email',
  auth_url     text NOT NULL,
  token_url    text NOT NULL,
  jwks_url     text NOT NULL,
  algorithms   jsonb NOT NULL DEFAULT '[]',
  enabled      boolean NOT NULL DEFAULT true,
  allow_create boolean NOT NULL DEFAULT false,
  allow_admin  boolean NOT NULL DEFAULT false,
  enforces_2fa boolean NOT NULL DEFAULT false,
  mfa_acr      text NOT NULL DEFAULT '',
  mapping      jsonb NOT NULL DEFAULT '{}',
  created_at   bigint NOT NULL,
  updated_at   bigint NOT NULL
);

CREATE TABLE user_oidc_identities (
  id            uuid PRIMARY KEY,
  user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  provider_id   uuid NOT NULL REFERENCES oidc_providers (id) ON DELETE CASCADE,
  issuer        text NOT NULL,
  subject       text NOT NULL,
  label         text NOT NULL DEFAULT '',
  created_at    bigint NOT NULL,
  last_login_at bigint,
  UNIQUE (provider_id, subject),
  UNIQUE (user_id, provider_id)
);

-- +goose Down
DROP TABLE user_oidc_identities;
DROP TABLE oidc_providers;
