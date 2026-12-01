-- name: CreateUser :exec
INSERT INTO users (id, username, username_norm, display_name, password_hash, role,
                   is_disabled, max_content_rating, prefs, created_at)
VALUES (sqlc.arg(id), sqlc.arg(username), sqlc.arg(username_norm), sqlc.arg(display_name),
        sqlc.arg(password_hash), sqlc.arg(role), sqlc.arg(is_disabled),
        sqlc.narg(max_content_rating), sqlc.arg(prefs), sqlc.arg(created_at));

-- name: GetUserByID :one
SELECT * FROM users WHERE id = sqlc.arg(id);

-- name: GetUserByUsernameNorm :one
SELECT * FROM users WHERE username_norm = sqlc.arg(username_norm);

-- name: ListUsers :many
SELECT * FROM users ORDER BY username_norm;

-- name: CountUsers :one
SELECT COUNT(*) FROM users;

-- name: CountUsersByRole :one
SELECT COUNT(*) FROM users WHERE role = sqlc.arg(role);

-- name: SetUserLastLogin :exec
UPDATE users SET last_login_at = sqlc.arg(last_login_at) WHERE id = sqlc.arg(id);

-- name: SetUserPasswordHash :execrows
UPDATE users SET password_hash = sqlc.arg(password_hash) WHERE id = sqlc.arg(id);
