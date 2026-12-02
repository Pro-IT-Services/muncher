-- Downloads made for watching offline.

-- name: InsertDownload :exec
INSERT INTO downloads (id, user_id, item_id, version_id, quality, state, file_name, created_at)
VALUES (sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(item_id), sqlc.narg(version_id), sqlc.arg(quality), sqlc.arg(state),
        sqlc.arg(file_name), sqlc.arg(created_at));

-- name: GetDownload :one
SELECT * FROM downloads WHERE id = sqlc.arg(id);

-- name: ListUserDownloads :many
SELECT * FROM downloads WHERE user_id = sqlc.arg(user_id) ORDER BY created_at DESC, id DESC;

-- name: SetDownloadState :execrows
UPDATE downloads SET state = sqlc.arg(state), progress = sqlc.arg(progress), size = sqlc.narg(size), error = sqlc.arg(error),
                     finished_at = sqlc.narg(finished_at), expires_at = sqlc.narg(expires_at)
WHERE id = sqlc.arg(id);

-- name: SetDownloadProgress :exec
UPDATE downloads SET progress = sqlc.arg(progress) WHERE id = sqlc.arg(id);

-- name: DeleteDownload :execrows
DELETE FROM downloads WHERE id = sqlc.arg(id);

-- name: ListExpiredDownloads :many
SELECT * FROM downloads WHERE state = 'ready' AND expires_at IS NOT NULL AND expires_at <= sqlc.arg(now);

-- name: ListDownloadsInState :many
SELECT * FROM downloads WHERE state = sqlc.arg(state) ORDER BY created_at, id;

-- name: CountUserDownloads :one
SELECT COUNT(*) FROM downloads WHERE user_id = sqlc.arg(user_id) AND state IN ('queued', 'converting', 'ready');
