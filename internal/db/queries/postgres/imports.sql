-- name: ImportUserItemData :execrows
-- (PostgreSQL only: the SQLite repository compares in Go, inside its one
-- writing transaction at a time.)
-- Writes merged watch state only if the row is still as it was read (no
-- row: seen_updated_at -1), so a write that came in between is never
-- overwritten; the caller reads again and merges anew.
INSERT INTO user_item_data (user_id, item_id, played, play_count, position_ms, last_played_at, is_favorite, updated_at)
VALUES (sqlc.arg(user_id), sqlc.arg(item_id), sqlc.arg(played), sqlc.arg(play_count), sqlc.arg(position_ms),
        sqlc.narg(last_played_at), sqlc.arg(is_favorite), sqlc.arg(updated_at))
ON CONFLICT (user_id, item_id) DO UPDATE
SET played = excluded.played, play_count = excluded.play_count, position_ms = excluded.position_ms,
    last_played_at = excluded.last_played_at, is_favorite = excluded.is_favorite, updated_at = excluded.updated_at
WHERE user_item_data.updated_at = CAST(sqlc.arg(seen_updated_at) AS BIGINT)
  AND user_item_data.played = sqlc.arg(seen_played)
  AND user_item_data.play_count = CAST(sqlc.arg(seen_play_count) AS BIGINT)
  AND user_item_data.position_ms = CAST(sqlc.arg(seen_position_ms) AS BIGINT)
  AND COALESCE(user_item_data.last_played_at, -1) = CAST(sqlc.arg(seen_last_played_at) AS BIGINT)
  AND user_item_data.is_favorite = sqlc.arg(seen_favorite);
