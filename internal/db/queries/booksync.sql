-- name: InsertAppPassword :exec
INSERT INTO app_passwords (id, user_id, name, scope, password_hash, kosync_hash, created_at)
VALUES (sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(name), sqlc.arg(scope), sqlc.arg(password_hash),
        sqlc.arg(kosync_hash), sqlc.arg(created_at));

-- name: ListAppPasswordsByUser :many
SELECT * FROM app_passwords WHERE user_id = sqlc.arg(user_id) ORDER BY created_at DESC, id;

-- name: CountAppPasswordsByUser :one
SELECT COUNT(*) FROM app_passwords WHERE user_id = sqlc.arg(user_id);

-- name: TouchAppPassword :exec
UPDATE app_passwords SET last_used_at = sqlc.arg(last_used_at), last_ip = sqlc.arg(last_ip) WHERE id = sqlc.arg(id);

-- name: DeleteAppPassword :execrows
DELETE FROM app_passwords WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);

-- name: DeleteAppPasswordsByUser :execrows
DELETE FROM app_passwords WHERE user_id = sqlc.arg(user_id);

-- name: ListBookDigestsByLibrary :many
SELECT d.file_id, d.digest, d.size, d.mtime FROM book_digests d
JOIN media_files f ON f.id = d.file_id
WHERE f.library_id = sqlc.arg(library_id);

-- name: UpsertBookDigest :exec
INSERT INTO book_digests (file_id, digest, size, mtime)
VALUES (sqlc.arg(file_id), sqlc.arg(digest), sqlc.arg(size), sqlc.arg(mtime))
ON CONFLICT (file_id) DO UPDATE SET digest = excluded.digest, size = excluded.size, mtime = excluded.mtime;

-- name: ListFilesByDigest :many
-- Present files with a document id, oldest first.
SELECT d.file_id FROM book_digests d
JOIN media_files f ON f.id = d.file_id
WHERE d.digest = sqlc.arg(digest) AND f.missing_since IS NULL
ORDER BY f.created_at, f.id;

-- name: GetKOSyncProgress :one
SELECT * FROM kosync_progress WHERE user_id = sqlc.arg(user_id) AND document = sqlc.arg(document);

-- name: UpsertKOSyncProgress :exec
INSERT INTO kosync_progress (user_id, document, progress, percentage, device, device_id, locator, updated_at)
VALUES (sqlc.arg(user_id), sqlc.arg(document), sqlc.arg(progress), sqlc.arg(percentage), sqlc.arg(device),
        sqlc.arg(device_id), sqlc.arg(locator), sqlc.arg(updated_at))
ON CONFLICT (user_id, document) DO UPDATE SET progress = excluded.progress, percentage = excluded.percentage,
  device = excluded.device, device_id = excluded.device_id, locator = excluded.locator, updated_at = excluded.updated_at;

-- name: CountKOSyncProgress :one
SELECT COUNT(*) FROM kosync_progress WHERE user_id = sqlc.arg(user_id);
