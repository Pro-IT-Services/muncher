-- name: GetUserItemData :one
SELECT * FROM user_item_data WHERE user_id = sqlc.arg(user_id) AND item_id = sqlc.arg(item_id);

-- name: UpsertUserItemData :exec
INSERT INTO user_item_data (user_id, item_id, played, play_count, position_ms, last_played_at, is_favorite, updated_at, locator)
VALUES (sqlc.arg(user_id), sqlc.arg(item_id), sqlc.arg(played), sqlc.arg(play_count), sqlc.arg(position_ms),
        sqlc.narg(last_played_at), sqlc.arg(is_favorite), sqlc.arg(updated_at), sqlc.arg(locator))
ON CONFLICT (user_id, item_id) DO UPDATE
SET played = excluded.played, play_count = excluded.play_count, position_ms = excluded.position_ms,
    last_played_at = excluded.last_played_at, is_favorite = excluded.is_favorite, updated_at = excluded.updated_at,
    locator = excluded.locator;

-- Carry watch state to an item that replaces another (a renamed file).
-- Existing state on the target wins.
-- name: CopyUserItemData :exec
INSERT INTO user_item_data (user_id, item_id, played, play_count, position_ms, last_played_at, is_favorite, updated_at, locator)
SELECT d.user_id, sqlc.arg(to_item_id), d.played, d.play_count, d.position_ms, d.last_played_at, d.is_favorite, d.updated_at, d.locator
FROM user_item_data d WHERE d.item_id = sqlc.arg(from_item_id)
ON CONFLICT (user_id, item_id) DO NOTHING;
