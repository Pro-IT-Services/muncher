-- Hidden from Continue Watching.

-- name: UpsertHiddenWatching :exec
INSERT INTO user_hidden_watching (user_id, item_id, hidden_at)
VALUES (sqlc.arg(user_id), sqlc.arg(item_id), sqlc.arg(hidden_at))
ON CONFLICT (user_id, item_id) DO UPDATE SET hidden_at = excluded.hidden_at;

-- name: DeleteHiddenWatching :exec
DELETE FROM user_hidden_watching WHERE user_id = sqlc.arg(user_id) AND item_id = sqlc.arg(item_id);

-- name: CountHiddenWatching :one
SELECT COUNT(*) FROM user_hidden_watching WHERE user_id = sqlc.arg(user_id) AND item_id = sqlc.arg(item_id);

-- Next Up: for each show the person watched from `since` on, the first
-- available unwatched episode after the one they watched last (specials
-- are left out). Shows whose last episode is still in progress are left
-- out (Continue Watching has it), and so are shows the person hid. The
-- episode must be one the person may see.
-- name: ListNextUp :many
SELECT n.id AS episode_id, n.show_id AS show_id, CAST(a.last_played_at AS BIGINT) AS last_played_at
FROM (
  SELECT e.show_id AS show_id, CAST(MAX(u.last_played_at) AS BIGINT) AS last_played_at
  FROM user_item_data u JOIN items e ON e.id = u.item_id
  WHERE u.user_id = sqlc.arg(user_id) AND e.kind = 'episode' AND e.show_id IS NOT NULL
    AND u.last_played_at IS NOT NULL AND u.last_played_at >= sqlc.arg(since)
    AND (u.played = TRUE OR u.position_ms > 0)
  GROUP BY e.show_id
) a
JOIN items last_ep ON last_ep.id = (
  SELECT e2.id FROM user_item_data u2 JOIN items e2 ON e2.id = u2.item_id
  WHERE u2.user_id = sqlc.arg(user_id) AND e2.show_id = a.show_id AND e2.kind = 'episode'
    AND u2.last_played_at = a.last_played_at AND (u2.played = TRUE OR u2.position_ms > 0)
  ORDER BY COALESCE(e2.parent_index_number, 0) DESC, COALESCE(e2.index_number, 0) DESC, e2.id LIMIT 1)
JOIN user_item_data lu ON lu.item_id = last_ep.id AND lu.user_id = sqlc.arg(user_id)
JOIN items n ON n.id = (
  SELECT c.id FROM items c
  WHERE c.show_id = a.show_id AND c.kind = 'episode' AND c.available = TRUE
    AND COALESCE(c.parent_index_number, 0) > 0
    AND (COALESCE(c.parent_index_number, 0) > COALESCE(last_ep.parent_index_number, 0)
         OR (COALESCE(c.parent_index_number, 0) = COALESCE(last_ep.parent_index_number, 0)
             AND COALESCE(c.index_number, 0) > COALESCE(last_ep.index_number, 0)))
    AND NOT EXISTS (SELECT 1 FROM user_item_data x
                    WHERE x.user_id = sqlc.arg(user_id) AND x.item_id = c.id AND x.played = TRUE)
  ORDER BY COALESCE(c.parent_index_number, 0), COALESCE(c.index_number, 0), c.id LIMIT 1)
WHERE lu.played = TRUE
  AND NOT EXISTS (SELECT 1 FROM user_hidden_watching h
                  WHERE h.user_id = sqlc.arg(user_id) AND h.item_id = a.show_id)
  -- Viewer access: admins see everything; others their libraries, within their age limit.
  AND EXISTS (SELECT 1 FROM users v WHERE v.id = sqlc.arg(user_id)
        AND (v.role IN ('owner', 'admin') OR (
             (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
                                                WHERE vl.user_id = v.id AND vl.library_id = n.library_id))
             AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(n.show_id, n.id)),
                    CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age))))
ORDER BY a.last_played_at DESC, n.id
LIMIT sqlc.arg(row_limit);

-- Ratings.

-- name: UpsertUserRating :exec
INSERT INTO user_ratings (user_id, item_id, rating, updated_at)
VALUES (sqlc.arg(user_id), sqlc.arg(item_id), sqlc.arg(rating), sqlc.arg(updated_at))
ON CONFLICT (user_id, item_id) DO UPDATE SET rating = excluded.rating, updated_at = excluded.updated_at;

-- name: DeleteUserRating :exec
DELETE FROM user_ratings WHERE user_id = sqlc.arg(user_id) AND item_id = sqlc.arg(item_id);

-- name: GetUserRating :one
SELECT rating FROM user_ratings WHERE user_id = sqlc.arg(user_id) AND item_id = sqlc.arg(item_id);

-- Watchlist.

-- name: InsertWatchlistEntry :exec
INSERT INTO user_watchlist (id, user_id, kind, item_id, tmdb_id, title, year, poster_url, added_at, linked_at)
VALUES (sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(kind), sqlc.narg(item_id), sqlc.narg(tmdb_id), sqlc.arg(title),
        sqlc.narg(year), sqlc.arg(poster_url), sqlc.arg(added_at), sqlc.narg(linked_at))
ON CONFLICT DO NOTHING;

-- name: ListWatchlist :many
SELECT id, user_id, kind, item_id, tmdb_id, title, year, poster_url, added_at, linked_at
FROM user_watchlist WHERE user_id = sqlc.arg(user_id)
ORDER BY added_at DESC, id;

-- name: CountWatchlist :one
SELECT COUNT(*) FROM user_watchlist WHERE user_id = sqlc.arg(user_id);

-- name: CountWatchlistItem :one
SELECT COUNT(*) FROM user_watchlist WHERE user_id = sqlc.arg(user_id) AND item_id = sqlc.arg(item_id);

-- name: CountWatchlistTmdb :one
SELECT COUNT(*) FROM user_watchlist
WHERE user_id = sqlc.arg(user_id) AND kind = sqlc.arg(kind) AND tmdb_id = sqlc.arg(tmdb_id);

-- name: DeleteWatchlistByItem :execrows
DELETE FROM user_watchlist WHERE user_id = sqlc.arg(user_id) AND item_id = sqlc.arg(item_id);

-- A TMDb title the person put on the list, whether it has arrived or not.
-- name: DeleteWatchlistByTmdb :execrows
DELETE FROM user_watchlist WHERE user_id = sqlc.arg(user_id) AND kind = sqlc.arg(kind) AND tmdb_id = sqlc.arg(tmdb_id);

-- An unlinked entry that waits for a TMDb title, removed when the person
-- adds the library title itself.
-- name: DeleteWatchlistWaiting :execrows
DELETE FROM user_watchlist
WHERE user_id = sqlc.arg(user_id) AND kind = sqlc.arg(kind) AND tmdb_id = sqlc.arg(tmdb_id) AND item_id IS NULL;

-- Waiting entries whose TMDb title is now an available title in some library.
-- Whether the person may see it is for the caller to check.
-- name: ListWatchlistArrivals :many
SELECT w.id AS entry_id, w.user_id AS user_id, w.title AS title, i.id AS item_id
FROM user_watchlist w
JOIN item_external_ids x ON x.provider = 'tmdb' AND x.external_id = CAST(w.tmdb_id AS TEXT)
JOIN items i ON i.id = x.item_id AND i.kind = w.kind AND i.available = TRUE
WHERE w.item_id IS NULL
ORDER BY w.added_at, w.id, i.id;

-- The same for one person: what the signed-in person's own list needs.
-- name: ListWatchlistArrivalsForUser :many
SELECT w.id AS entry_id, w.user_id AS user_id, w.title AS title, i.id AS item_id
FROM user_watchlist w
JOIN item_external_ids x ON x.provider = 'tmdb' AND x.external_id = CAST(w.tmdb_id AS TEXT)
JOIN items i ON i.id = x.item_id AND i.kind = w.kind AND i.available = TRUE
WHERE w.item_id IS NULL AND w.user_id = sqlc.arg(user_id)
ORDER BY w.added_at, w.id, i.id;

-- When the scanner moves a title to a new item (a renamed folder) the
-- people's thumbs, hidden flags and watchlist entries go with it.
-- name: CopyUserRatings :exec
INSERT INTO user_ratings (user_id, item_id, rating, updated_at)
SELECT r.user_id, sqlc.arg(to_item_id), r.rating, r.updated_at
FROM user_ratings r WHERE r.item_id = sqlc.arg(from_item_id)
ON CONFLICT (user_id, item_id) DO NOTHING;

-- name: CopyHiddenWatching :exec
INSERT INTO user_hidden_watching (user_id, item_id, hidden_at)
SELECT h.user_id, sqlc.arg(to_item_id), h.hidden_at
FROM user_hidden_watching h WHERE h.item_id = sqlc.arg(from_item_id)
ON CONFLICT (user_id, item_id) DO NOTHING;

-- Entries of people who have the new title on their list already stay
-- behind and go with the old item.
-- name: MoveWatchlistItem :exec
UPDATE user_watchlist SET item_id = sqlc.arg(to_item_id)
WHERE user_watchlist.item_id = sqlc.arg(from_item_id)
  AND NOT EXISTS (SELECT 1 FROM user_watchlist y
                  WHERE y.user_id = user_watchlist.user_id AND y.item_id = sqlc.arg(to_item_id));

-- Before an item is deleted, entries that name a TMDb title go back to
-- waiting for it (unless the person already waits for that title).
-- name: DetachWatchlistItem :exec
UPDATE user_watchlist SET item_id = NULL, linked_at = NULL
WHERE user_watchlist.item_id = sqlc.arg(item_id) AND user_watchlist.tmdb_id IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM user_watchlist y
                  WHERE y.user_id = user_watchlist.user_id AND y.kind = user_watchlist.kind
                    AND y.tmdb_id = user_watchlist.tmdb_id AND y.item_id IS NULL);

-- The same for the movies and shows a library clean-up is about to delete:
-- unavailable movies, and shows with no available episode.
-- name: DetachWatchlistUnavailable :exec
UPDATE user_watchlist SET item_id = NULL, linked_at = NULL
WHERE user_watchlist.tmdb_id IS NOT NULL
  AND user_watchlist.item_id IN (
    SELECT i.id FROM items i
    WHERE i.library_id = sqlc.arg(library_id)
      AND ((i.kind = 'movie' AND i.available = FALSE)
           OR (i.kind = 'show' AND NOT EXISTS (SELECT 1 FROM items e WHERE e.show_id = i.id AND e.available = TRUE))))
  AND NOT EXISTS (SELECT 1 FROM user_watchlist y
                  WHERE y.user_id = user_watchlist.user_id AND y.kind = user_watchlist.kind
                    AND y.tmdb_id = user_watchlist.tmdb_id AND y.item_id IS NULL);

-- Links a waiting entry, unless the person has that title on their list already.
-- name: LinkWatchlistEntry :execrows
UPDATE user_watchlist SET item_id = sqlc.arg(item_id), linked_at = sqlc.arg(linked_at)
WHERE user_watchlist.id = sqlc.arg(id) AND user_watchlist.item_id IS NULL
  AND NOT EXISTS (SELECT 1 FROM user_watchlist y
                  WHERE y.user_id = user_watchlist.user_id AND y.item_id = sqlc.arg(item_id));

-- name: DeleteWaitingWatchlistEntry :execrows
DELETE FROM user_watchlist WHERE id = sqlc.arg(id) AND item_id IS NULL;
