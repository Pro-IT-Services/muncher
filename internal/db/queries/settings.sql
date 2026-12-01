-- Shared by both dialects: sqlc compiles this file once for SQLite and once for
-- PostgreSQL. Keep to SQL both understand; dialect-only queries go in
-- queries/sqlite or queries/postgres.

-- name: GetSetting :one
SELECT value FROM settings WHERE key = sqlc.arg(key);

-- name: UpsertSetting :exec
INSERT INTO settings (key, value, updated_at)
VALUES (sqlc.arg(key), sqlc.arg(value), sqlc.arg(updated_at))
ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at;

-- name: ListSettings :many
SELECT key, value, updated_at FROM settings ORDER BY key;
