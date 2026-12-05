-- Single sign-on (OpenID Connect) providers and linked identities.

-- name: ListOIDCProviders :many
SELECT * FROM oidc_providers ORDER BY created_at, id;

-- name: GetOIDCProvider :one
SELECT * FROM oidc_providers WHERE id = sqlc.arg(id);

-- name: InsertOIDCProvider :exec
INSERT INTO oidc_providers (id, name, issuer, client_id, secret_enc, scopes, auth_url, token_url, jwks_url,
  algorithms, enabled, allow_create, allow_admin, enforces_2fa, mfa_acr, mapping, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(name), sqlc.arg(issuer), sqlc.arg(client_id), sqlc.arg(secret_enc), sqlc.arg(scopes),
  sqlc.arg(auth_url), sqlc.arg(token_url), sqlc.arg(jwks_url), sqlc.arg(algorithms), sqlc.arg(enabled),
  sqlc.arg(allow_create), sqlc.arg(allow_admin), sqlc.arg(enforces_2fa), sqlc.arg(mfa_acr), sqlc.arg(mapping),
  sqlc.arg(created_at), sqlc.arg(updated_at));

-- name: UpdateOIDCProvider :execrows
UPDATE oidc_providers SET name = sqlc.arg(name), issuer = sqlc.arg(issuer), client_id = sqlc.arg(client_id),
  secret_enc = sqlc.arg(secret_enc), scopes = sqlc.arg(scopes), auth_url = sqlc.arg(auth_url),
  token_url = sqlc.arg(token_url), jwks_url = sqlc.arg(jwks_url), algorithms = sqlc.arg(algorithms),
  enabled = sqlc.arg(enabled), allow_create = sqlc.arg(allow_create), allow_admin = sqlc.arg(allow_admin),
  enforces_2fa = sqlc.arg(enforces_2fa), mfa_acr = sqlc.arg(mfa_acr), mapping = sqlc.arg(mapping),
  updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: DeleteOIDCProvider :execrows
DELETE FROM oidc_providers WHERE id = sqlc.arg(id);

-- name: GetOIDCIdentity :one
-- The identity is the provider's issuer and subject together: an identity
-- stored under another issuer (the provider's address was changed) does
-- not match.
SELECT * FROM user_oidc_identities
WHERE provider_id = sqlc.arg(provider_id) AND issuer = sqlc.arg(issuer) AND subject = sqlc.arg(subject);

-- name: ListUserOIDCIdentities :many
SELECT * FROM user_oidc_identities WHERE user_id = sqlc.arg(user_id) ORDER BY created_at, id;

-- name: InsertOIDCIdentity :exec
INSERT INTO user_oidc_identities (id, user_id, provider_id, issuer, subject, label, created_at, last_login_at)
VALUES (sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(provider_id), sqlc.arg(issuer), sqlc.arg(subject), sqlc.arg(label),
  sqlc.arg(created_at), sqlc.arg(last_login_at));

-- name: TouchOIDCIdentity :exec
UPDATE user_oidc_identities SET last_login_at = sqlc.arg(last_login_at) WHERE id = sqlc.arg(id);

-- name: DeleteOIDCIdentity :execrows
DELETE FROM user_oidc_identities WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);

-- name: DeleteProviderOIDCIdentities :execrows
DELETE FROM user_oidc_identities WHERE provider_id = sqlc.arg(provider_id);

-- name: DeleteUserOIDCIdentities :execrows
DELETE FROM user_oidc_identities WHERE user_id = sqlc.arg(user_id);
