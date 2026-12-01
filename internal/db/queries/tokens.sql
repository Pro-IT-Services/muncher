-- name: InsertToken :exec
INSERT INTO auth_tokens (id, user_id, device_id, kind, name, token_hash, scopes, created_at, expires_at)
VALUES (sqlc.arg(id), sqlc.arg(user_id), sqlc.narg(device_id), sqlc.arg(kind), sqlc.arg(name),
        sqlc.arg(token_hash), sqlc.arg(scopes), sqlc.arg(created_at), sqlc.narg(expires_at));

-- name: GetTokenByHash :one
SELECT * FROM auth_tokens WHERE token_hash = sqlc.arg(token_hash);

-- name: TouchToken :exec
UPDATE auth_tokens SET last_used_at = sqlc.arg(last_used_at) WHERE id = sqlc.arg(id);

-- name: RevokeToken :execrows
UPDATE auth_tokens SET revoked_at = sqlc.arg(revoked_at)
WHERE id = sqlc.arg(id) AND revoked_at IS NULL;

-- name: RevokeTokensForDevice :exec
UPDATE auth_tokens SET revoked_at = sqlc.arg(revoked_at)
WHERE device_id = sqlc.arg(device_id) AND revoked_at IS NULL;

-- name: ListTokensByUser :many
SELECT * FROM auth_tokens WHERE user_id = sqlc.arg(user_id) ORDER BY created_at DESC, id;

-- name: RevokeTokensForUser :exec
UPDATE auth_tokens SET revoked_at = sqlc.arg(revoked_at) WHERE user_id = sqlc.arg(user_id) AND revoked_at IS NULL;
