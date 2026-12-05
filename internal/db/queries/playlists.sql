-- Playlists: each person's own lists of tracks.

-- name: InsertPlaylist :exec
INSERT INTO playlists (id, user_id, name, rules, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(name), sqlc.arg(rules), sqlc.arg(created_at), sqlc.arg(updated_at));

-- Counts and durations cover the entries whose track is available.
-- name: GetPlaylist :one
SELECT p.id, p.user_id, p.name, p.rules, p.created_at, p.updated_at,
       (SELECT COUNT(*) FROM playlist_entries e JOIN items i ON i.id = e.item_id
        WHERE e.playlist_id = p.id AND i.available = TRUE) AS entry_count,
       CAST(COALESCE((SELECT SUM(i.runtime_ms) FROM playlist_entries e JOIN items i ON i.id = e.item_id
        WHERE e.playlist_id = p.id AND i.available = TRUE), 0) AS BIGINT) AS duration_ms
FROM playlists p WHERE p.id = sqlc.arg(id);

-- name: ListUserPlaylists :many
SELECT p.id, p.user_id, p.name, p.rules, p.created_at, p.updated_at,
       (SELECT COUNT(*) FROM playlist_entries e JOIN items i ON i.id = e.item_id
        WHERE e.playlist_id = p.id AND i.available = TRUE) AS entry_count,
       CAST(COALESCE((SELECT SUM(i.runtime_ms) FROM playlist_entries e JOIN items i ON i.id = e.item_id
        WHERE e.playlist_id = p.id AND i.available = TRUE), 0) AS BIGINT) AS duration_ms
FROM playlists p WHERE p.user_id = sqlc.arg(user_id)
ORDER BY lower(p.name), p.id;

-- name: RenamePlaylist :execrows
UPDATE playlists SET name = sqlc.arg(name), updated_at = sqlc.arg(updated_at) WHERE id = sqlc.arg(id);

-- name: TouchPlaylist :exec
UPDATE playlists SET updated_at = sqlc.arg(updated_at) WHERE id = sqlc.arg(id);

-- name: DeletePlaylist :execrows
DELETE FROM playlists WHERE id = sqlc.arg(id);

-- name: ListPlaylistEntries :many
SELECT * FROM playlist_entries WHERE playlist_id = sqlc.arg(playlist_id) ORDER BY position, id;

-- name: CountPlaylistEntries :one
SELECT COUNT(*) FROM playlist_entries WHERE playlist_id = sqlc.arg(playlist_id);

-- name: LastPlaylistPosition :one
SELECT CAST(COALESCE(MAX(position), -1) AS BIGINT) FROM playlist_entries WHERE playlist_id = sqlc.arg(playlist_id);

-- name: InsertPlaylistEntry :exec
INSERT INTO playlist_entries (id, playlist_id, item_id, position, added_at)
VALUES (sqlc.arg(id), sqlc.arg(playlist_id), sqlc.arg(item_id), sqlc.arg(position), sqlc.arg(added_at));

-- name: DeletePlaylistEntry :execrows
DELETE FROM playlist_entries WHERE id = sqlc.arg(id) AND playlist_id = sqlc.arg(playlist_id);

-- name: SetPlaylistEntryPosition :exec
UPDATE playlist_entries SET position = sqlc.arg(position) WHERE id = sqlc.arg(id) AND playlist_id = sqlc.arg(playlist_id);

-- name: SetPlaylistRules :execrows
UPDATE playlists SET rules = sqlc.arg(rules), updated_at = sqlc.arg(updated_at) WHERE id = sqlc.arg(id);
