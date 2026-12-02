-- Household: notifications, per-user history, content ages.

-- name: InsertNotification :exec
INSERT INTO notifications (id, user_id, kind, title, body, link, created_at)
VALUES (sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(kind), sqlc.arg(title), sqlc.arg(body), sqlc.arg(link), sqlc.arg(created_at));

-- name: ListNotifications :many
SELECT * FROM notifications WHERE user_id = sqlc.arg(user_id)
ORDER BY created_at DESC, id DESC LIMIT sqlc.arg(row_limit);

-- name: CountUnreadNotifications :one
SELECT COUNT(*) FROM notifications WHERE user_id = sqlc.arg(user_id) AND read_at IS NULL;

-- name: MarkNotificationsRead :exec
UPDATE notifications SET read_at = sqlc.arg(read_at) WHERE user_id = sqlc.arg(user_id) AND read_at IS NULL;

-- name: DeleteOldNotifications :execrows
DELETE FROM notifications WHERE created_at < sqlc.arg(before);

-- name: ListPlaysByUser :many
SELECT * FROM play_history WHERE user_id = sqlc.arg(user_id)
ORDER BY started_at DESC, id DESC LIMIT sqlc.arg(row_limit);

-- name: ListPlaysSince :many
SELECT * FROM play_history WHERE started_at >= sqlc.arg(since) ORDER BY started_at, id;

-- name: ListItemsMissingContentAge :many
SELECT id, content_rating FROM items
WHERE content_rating <> '' AND content_age IS NULL AND id > sqlc.arg(after)
ORDER BY id LIMIT sqlc.arg(row_limit);

-- name: SetItemContentAge :exec
UPDATE items SET content_age = sqlc.narg(content_age) WHERE id = sqlc.arg(id);

-- name: ListItemsAddedSince :many
-- New movies and episodes of a library, for "new on the server" notifications.
SELECT id, kind, title, show_id, index_number, parent_index_number FROM items
WHERE library_id = sqlc.arg(library_id) AND added_at >= sqlc.arg(since) AND kind IN ('movie', 'episode', 'audiobook', 'book')
  AND available = TRUE
ORDER BY added_at, id;
