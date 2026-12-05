-- Outgoing notifications: channels and per-person choices.

-- name: ListNotifyChannels :many
SELECT * FROM notify_channels ORDER BY created_at, id;

-- name: GetNotifyChannel :one
SELECT * FROM notify_channels WHERE id = sqlc.arg(id);

-- name: InsertNotifyChannel :exec
INSERT INTO notify_channels (id, kind, name, enabled, config, secret_enc, allow_local, events, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(kind), sqlc.arg(name), sqlc.arg(enabled), sqlc.arg(config), sqlc.arg(secret_enc),
        sqlc.arg(allow_local), sqlc.arg(events), sqlc.arg(created_at), sqlc.arg(updated_at));

-- name: UpdateNotifyChannel :execrows
UPDATE notify_channels SET name = sqlc.arg(name), enabled = sqlc.arg(enabled), config = sqlc.arg(config),
  secret_enc = sqlc.arg(secret_enc), allow_local = sqlc.arg(allow_local), events = sqlc.arg(events),
  updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: SetNotifyChannelStatus :exec
UPDATE notify_channels SET last_status = sqlc.arg(last_status), last_at = sqlc.arg(last_at) WHERE id = sqlc.arg(id);

-- name: DeleteNotifyChannel :execrows
DELETE FROM notify_channels WHERE id = sqlc.arg(id);

-- name: GetNotifyPrefs :one
SELECT * FROM notify_prefs WHERE user_id = sqlc.arg(user_id);

-- name: UpsertNotifyPrefs :exec
INSERT INTO notify_prefs (user_id, email, ntfy_topic, routes, updated_at, email_verified, verify_hash, verify_expires,
  verify_attempts, verify_sent)
VALUES (sqlc.arg(user_id), sqlc.arg(email), sqlc.arg(ntfy_topic), sqlc.arg(routes), sqlc.arg(updated_at),
  sqlc.arg(email_verified), sqlc.arg(verify_hash), sqlc.arg(verify_expires), sqlc.arg(verify_attempts), sqlc.arg(verify_sent))
ON CONFLICT (user_id) DO UPDATE SET email = excluded.email, ntfy_topic = excluded.ntfy_topic,
  routes = excluded.routes, updated_at = excluded.updated_at, email_verified = excluded.email_verified,
  verify_hash = excluded.verify_hash, verify_expires = excluded.verify_expires,
  verify_attempts = excluded.verify_attempts, verify_sent = excluded.verify_sent;

-- name: ListUsersPlayingSince :many
-- People watching now: a progress report at or after since, and a play that has not ended
-- (started at or after plays_since).
SELECT DISTINCT d.user_id FROM user_item_data d
WHERE d.last_played_at >= sqlc.arg(since)
  AND EXISTS (SELECT 1 FROM play_history p WHERE p.user_id = d.user_id AND p.stopped_at IS NULL
              AND p.started_at >= sqlc.arg(plays_since));
