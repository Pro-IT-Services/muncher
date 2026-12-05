-- name: InsertItem :exec
INSERT INTO items (id, library_id, kind, parent_id, show_id, group_key, title, sort_title, original_title,
                   index_number, index_number_end, parent_index_number, year, premiere_date, runtime_ms,
                   available, search_text, added_at, updated_at, extra, content_age)
VALUES (sqlc.arg(id), sqlc.arg(library_id), sqlc.arg(kind), sqlc.narg(parent_id), sqlc.narg(show_id),
        sqlc.arg(group_key), sqlc.arg(title), sqlc.arg(sort_title), sqlc.arg(original_title),
        sqlc.narg(index_number), sqlc.narg(index_number_end), sqlc.narg(parent_index_number), sqlc.narg(year),
        sqlc.arg(premiere_date), sqlc.narg(runtime_ms), sqlc.arg(available), sqlc.arg(search_text), sqlc.arg(added_at), sqlc.arg(updated_at),
        sqlc.arg(extra), sqlc.narg(content_age));

-- name: SetItemExtra :exec
UPDATE items SET extra = sqlc.arg(extra), updated_at = sqlc.arg(updated_at) WHERE id = sqlc.arg(id);

-- name: GetItem :one
SELECT * FROM items WHERE id = sqlc.arg(id);

-- name: GetItemByGroupKey :one
SELECT * FROM items WHERE library_id = sqlc.arg(library_id) AND group_key = sqlc.arg(group_key);

-- name: UpdateItemNaming :exec
UPDATE items
SET title = sqlc.arg(title), sort_title = sqlc.arg(sort_title), index_number = sqlc.narg(index_number),
    index_number_end = sqlc.narg(index_number_end), parent_index_number = sqlc.narg(parent_index_number),
    year = sqlc.narg(year), premiere_date = sqlc.arg(premiere_date), search_text = sqlc.arg(search_text),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: SetItemRuntime :exec
UPDATE items SET runtime_ms = sqlc.narg(runtime_ms) WHERE id = sqlc.arg(id);

-- name: DeleteItem :exec
DELETE FROM items WHERE id = sqlc.arg(id);

-- name: CountItemChildren :one
SELECT COUNT(*) FROM items WHERE parent_id = sqlc.arg(parent_id);

-- Availability: movies, episodes and tracks are available when one of their
-- files is present; seasons, shows, albums and artists when one of their
-- children is.
-- name: RefreshLeafAvailability :exec
UPDATE items SET available = EXISTS (
    SELECT 1 FROM media_versions v JOIN media_files f ON f.version_id = v.id
    WHERE v.item_id = items.id AND f.missing_since IS NULL)
WHERE items.library_id = sqlc.arg(library_id) AND items.kind IN ('movie', 'episode', 'track', 'audiobook', 'book', 'photo', 'homevideo');

-- name: RefreshContainerAvailability :exec
UPDATE items SET available = EXISTS (
    SELECT 1 FROM items c WHERE c.parent_id = items.id AND c.available = TRUE)
WHERE items.library_id = sqlc.arg(library_id) AND items.kind = sqlc.arg(kind);

-- An album runs as long as its available tracks together.
-- name: RefreshAlbumRuntimes :exec
UPDATE items SET runtime_ms = (
    SELECT SUM(t.runtime_ms) FROM items t WHERE t.parent_id = items.id AND t.available = TRUE)
WHERE items.library_id = sqlc.arg(library_id) AND items.kind = 'album';

-- name: DeleteUnavailableLeaves :execrows
DELETE FROM items
WHERE library_id = sqlc.arg(library_id) AND kind IN ('movie', 'episode', 'track', 'audiobook', 'book', 'photo', 'homevideo') AND available = FALSE;

-- name: DeleteEmptyContainers :execrows
DELETE FROM items
WHERE items.library_id = sqlc.arg(library_id) AND items.kind = sqlc.arg(kind)
  AND NOT EXISTS (SELECT 1 FROM items c WHERE c.parent_id = items.id);

-- Browse cards: the item plus the caller's watch state and, for shows and
-- seasons, how many available episodes there are and how many are unplayed.
-- name: ListTopCards :many
SELECT i.id, i.kind, i.title, i.sort_title, i.year, i.runtime_ms, i.index_number, i.parent_index_number,
       i.added_at, i.show_id,
       COALESCE(u.played, FALSE) AS played,
       COALESCE(u.position_ms, 0) AS position_ms,
       (SELECT COUNT(*) FROM items e
         WHERE e.show_id = i.id AND e.kind = 'episode' AND e.available = TRUE) AS episode_count,
       (SELECT COUNT(*) FROM items e
         WHERE e.show_id = i.id AND e.kind = 'episode' AND e.available = TRUE
           AND NOT EXISTS (SELECT 1 FROM user_item_data ue
                           WHERE ue.item_id = e.id AND ue.user_id = sqlc.arg(user_id) AND ue.played = TRUE)) AS unplayed_count,
       -- sqlc cannot bind parameters in ORDER BY for SQLite, so the sort
       -- choice becomes a column: newest added, newest year, or title (0).
       CAST(CASE CAST(sqlc.arg(sort) AS TEXT)
              WHEN 'added' THEN i.added_at
              WHEN 'year' THEN COALESCE(i.year, 0)
              WHEN 'rating' THEN CAST(COALESCE(i.community_rating, 0) * 100 AS BIGINT)
              ELSE 0 END AS BIGINT) AS sort_key,
       CAST(COALESCE(CAST((SELECT im.id FROM images im WHERE im.item_id = i.id AND im.kind IN ('poster')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT),
                CAST((SELECT im.id FROM images im WHERE im.item_id = i.parent_id AND im.kind IN ('poster')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT),
                CAST((SELECT im.id FROM images im WHERE im.item_id = i.show_id AND im.kind IN ('poster')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT), '') AS TEXT) AS poster_id,
       CAST(COALESCE(CAST((SELECT im.id FROM images im WHERE im.item_id = i.id AND im.kind IN ('backdrop', 'still')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT),
                CAST((SELECT im.id FROM images im WHERE im.item_id = i.show_id AND im.kind IN ('backdrop', 'still')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT), '') AS TEXT) AS backdrop_id
FROM items i
LEFT JOIN user_item_data u ON u.item_id = i.id AND u.user_id = sqlc.arg(user_id)
WHERE i.library_id = sqlc.arg(library_id) AND i.kind IN ('movie', 'show') AND i.available = TRUE
  -- Mixed libraries (anime, documentaries) can be narrowed to movies or shows.
  AND (CAST(sqlc.arg(only_kind) AS TEXT) = '' OR i.kind = sqlc.arg(only_kind))
  AND (CAST(sqlc.arg(genre) AS TEXT) = '' OR EXISTS (
        SELECT 1 FROM item_tags it JOIN tags t ON t.id = it.tag_id
        WHERE it.item_id = i.id AND t.kind = 'genre' AND t.name = sqlc.arg(genre)))
  -- Viewer access: admins see everything; others their libraries, within their age limit.
  AND EXISTS (SELECT 1 FROM users v WHERE v.id = sqlc.arg(user_id)
        AND (v.role IN ('owner', 'admin') OR (
             (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
                                                WHERE vl.user_id = v.id AND vl.library_id = i.library_id))
             AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i.show_id, i.id)),
                    CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age))))
ORDER BY sort_key DESC, i.sort_title, i.id
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- name: CountTopCards :one
SELECT COUNT(*) FROM items i
WHERE i.library_id = sqlc.arg(library_id) AND i.kind IN ('movie', 'show') AND i.available = TRUE
  -- Mixed libraries (anime, documentaries) can be narrowed to movies or shows.
  AND (CAST(sqlc.arg(only_kind) AS TEXT) = '' OR i.kind = sqlc.arg(only_kind))
  AND (CAST(sqlc.arg(genre) AS TEXT) = '' OR EXISTS (
        SELECT 1 FROM item_tags it JOIN tags t ON t.id = it.tag_id
        WHERE it.item_id = i.id AND t.kind = 'genre' AND t.name = sqlc.arg(genre)))
  -- Viewer access: admins see everything; others their libraries, within their age limit.
  AND EXISTS (SELECT 1 FROM users v WHERE v.id = sqlc.arg(user_id)
        AND (v.role IN ('owner', 'admin') OR (
             (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
                                                WHERE vl.user_id = v.id AND vl.library_id = i.library_id))
             AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i.show_id, i.id)),
                    CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age))));

-- name: ListChildCards :many
SELECT i.id, i.kind, i.title, i.sort_title, i.year, i.runtime_ms, i.index_number, i.parent_index_number,
       i.added_at, i.show_id,
       COALESCE(u.played, FALSE) AS played,
       COALESCE(u.position_ms, 0) AS position_ms,
       (SELECT COUNT(*) FROM items e
         WHERE e.parent_id = i.id AND e.kind = 'episode' AND e.available = TRUE) AS episode_count,
       (SELECT COUNT(*) FROM items e
         WHERE e.parent_id = i.id AND e.kind = 'episode' AND e.available = TRUE
           AND NOT EXISTS (SELECT 1 FROM user_item_data ue
                           WHERE ue.item_id = e.id AND ue.user_id = sqlc.arg(user_id) AND ue.played = TRUE)) AS unplayed_count,
       CAST(COALESCE(CAST((SELECT im.id FROM images im WHERE im.item_id = i.id AND im.kind IN ('poster')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT),
                CAST((SELECT im.id FROM images im WHERE im.item_id = i.parent_id AND im.kind IN ('poster')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT),
                CAST((SELECT im.id FROM images im WHERE im.item_id = i.show_id AND im.kind IN ('poster')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT), '') AS TEXT) AS poster_id,
       CAST(COALESCE(CAST((SELECT im.id FROM images im WHERE im.item_id = i.id AND im.kind IN ('backdrop', 'still')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT),
                CAST((SELECT im.id FROM images im WHERE im.item_id = i.show_id AND im.kind IN ('backdrop', 'still')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT), '') AS TEXT) AS backdrop_id
FROM items i
LEFT JOIN user_item_data u ON u.item_id = i.id AND u.user_id = sqlc.arg(user_id)
WHERE i.parent_id = sqlc.arg(parent_id) AND i.available = TRUE
  -- Viewer access: admins see everything; others their libraries, within their age limit.
  AND EXISTS (SELECT 1 FROM users v WHERE v.id = sqlc.arg(user_id)
        AND (v.role IN ('owner', 'admin') OR (
             (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
                                                WHERE vl.user_id = v.id AND vl.library_id = i.library_id))
             AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i.show_id, i.id)),
                    CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age))))
ORDER BY COALESCE(i.index_number, 1000000), i.sort_title, i.id;

-- name: ListContinueWatching :many
SELECT i.id, i.kind, i.title, i.year, i.runtime_ms, i.index_number, i.parent_index_number, i.show_id,
       COALESCE(s.title, '') AS show_title,
       u.position_ms, u.last_played_at,
       CAST(COALESCE(CAST((SELECT im.id FROM images im WHERE im.item_id = i.id AND im.kind IN ('poster')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT),
                CAST((SELECT im.id FROM images im WHERE im.item_id = i.parent_id AND im.kind IN ('poster')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT),
                CAST((SELECT im.id FROM images im WHERE im.item_id = i.show_id AND im.kind IN ('poster')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT), '') AS TEXT) AS poster_id,
       CAST(COALESCE(CAST((SELECT im.id FROM images im WHERE im.item_id = i.id AND im.kind IN ('backdrop', 'still')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT),
                CAST((SELECT im.id FROM images im WHERE im.item_id = i.show_id AND im.kind IN ('backdrop', 'still')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT), '') AS TEXT) AS backdrop_id
FROM user_item_data u
JOIN items i ON i.id = u.item_id
LEFT JOIN items s ON s.id = i.show_id
WHERE u.user_id = sqlc.arg(user_id) AND u.position_ms > 0 AND u.played = FALSE
  AND i.available = TRUE AND i.kind IN ('movie', 'episode')
  -- Titles the person hid (the movie, or the episode's show) stay out until they play it again.
  AND NOT EXISTS (SELECT 1 FROM user_hidden_watching h
                  WHERE h.user_id = sqlc.arg(user_id) AND h.item_id = COALESCE(i.show_id, i.id))
  -- Viewer access: admins see everything; others their libraries, within their age limit.
  AND EXISTS (SELECT 1 FROM users v WHERE v.id = sqlc.arg(user_id)
        AND (v.role IN ('owner', 'admin') OR (
             (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
                                                WHERE vl.user_id = v.id AND vl.library_id = i.library_id))
             AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i.show_id, i.id)),
                    CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age))))
ORDER BY u.last_played_at DESC, i.id
LIMIT sqlc.arg(row_limit);

-- name: ListRecentlyAdded :many
SELECT i.id, i.kind, i.title, i.year, i.runtime_ms, i.index_number, i.parent_index_number, i.show_id,
       i.added_at, COALESCE(s.title, '') AS show_title,
       CAST(COALESCE(CAST((SELECT im.id FROM images im WHERE im.item_id = i.id AND im.kind IN ('poster')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT),
                CAST((SELECT im.id FROM images im WHERE im.item_id = i.parent_id AND im.kind IN ('poster')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT),
                CAST((SELECT im.id FROM images im WHERE im.item_id = i.show_id AND im.kind IN ('poster')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT), '') AS TEXT) AS poster_id,
       CAST(COALESCE(CAST((SELECT im.id FROM images im WHERE im.item_id = i.id AND im.kind IN ('backdrop', 'still')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT),
                CAST((SELECT im.id FROM images im WHERE im.item_id = i.show_id AND im.kind IN ('backdrop', 'still')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT), '') AS TEXT) AS backdrop_id
FROM items i
LEFT JOIN items s ON s.id = i.show_id
WHERE i.kind IN ('movie', 'episode') AND i.available = TRUE
  -- Viewer access: admins see everything; others their libraries, within their age limit.
  AND EXISTS (SELECT 1 FROM users v WHERE v.id = sqlc.arg(user_id)
        AND (v.role IN ('owner', 'admin') OR (
             (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
                                                WHERE vl.user_id = v.id AND vl.library_id = i.library_id))
             AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i.show_id, i.id)),
                    CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age))))
ORDER BY i.added_at DESC, i.id DESC
LIMIT sqlc.arg(row_limit);

-- name: ListPersonCards :many
SELECT i.id, i.kind, i.title, i.sort_title, i.year, i.runtime_ms, i.index_number, i.parent_index_number,
       i.added_at, i.show_id,
       COALESCE(u.played, FALSE) AS played,
       COALESCE(u.position_ms, 0) AS position_ms,
       (SELECT COUNT(*) FROM items e
         WHERE e.parent_id = i.id AND e.kind = 'episode' AND e.available = TRUE) AS episode_count,
       (SELECT COUNT(*) FROM items e
         WHERE e.parent_id = i.id AND e.kind = 'episode' AND e.available = TRUE
           AND NOT EXISTS (SELECT 1 FROM user_item_data ue
                           WHERE ue.item_id = e.id AND ue.user_id = sqlc.arg(user_id) AND ue.played = TRUE)) AS unplayed_count,
       CAST(COALESCE(CAST((SELECT im.id FROM images im WHERE im.item_id = i.id AND im.kind IN ('poster')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT),
                CAST((SELECT im.id FROM images im WHERE im.item_id = i.parent_id AND im.kind IN ('poster')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT),
                CAST((SELECT im.id FROM images im WHERE im.item_id = i.show_id AND im.kind IN ('poster')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT), '') AS TEXT) AS poster_id,
       CAST(COALESCE(CAST((SELECT im.id FROM images im WHERE im.item_id = i.id AND im.kind IN ('backdrop', 'still')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT),
                CAST((SELECT im.id FROM images im WHERE im.item_id = i.show_id AND im.kind IN ('backdrop', 'still')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT), '') AS TEXT) AS backdrop_id
FROM items i
LEFT JOIN user_item_data u ON u.item_id = i.id AND u.user_id = sqlc.arg(user_id)
WHERE i.available = TRUE AND i.kind IN ('movie', 'show')
  AND EXISTS (SELECT 1 FROM item_people ip WHERE ip.item_id = i.id AND ip.person_id = sqlc.arg(person_id))
  -- Viewer access: admins see everything; others their libraries, within their age limit.
  AND EXISTS (SELECT 1 FROM users v WHERE v.id = sqlc.arg(user_id)
        AND (v.role IN ('owner', 'admin') OR (
             (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
                                                WHERE vl.user_id = v.id AND vl.library_id = i.library_id))
             AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i.show_id, i.id)),
                    CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age))))
ORDER BY COALESCE(i.year, 0) DESC, i.sort_title, i.id;

-- name: ListCollectionCards :many
SELECT i.id, i.kind, i.title, i.sort_title, i.year, i.runtime_ms, i.index_number, i.parent_index_number,
       i.added_at, i.show_id,
       COALESCE(u.played, FALSE) AS played,
       COALESCE(u.position_ms, 0) AS position_ms,
       (SELECT COUNT(*) FROM items e
         WHERE e.parent_id = i.id AND e.kind = 'episode' AND e.available = TRUE) AS episode_count,
       (SELECT COUNT(*) FROM items e
         WHERE e.parent_id = i.id AND e.kind = 'episode' AND e.available = TRUE
           AND NOT EXISTS (SELECT 1 FROM user_item_data ue
                           WHERE ue.item_id = e.id AND ue.user_id = sqlc.arg(user_id) AND ue.played = TRUE)) AS unplayed_count,
       CAST(COALESCE(CAST((SELECT im.id FROM images im WHERE im.item_id = i.id AND im.kind IN ('poster')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT),
                CAST((SELECT im.id FROM images im WHERE im.item_id = i.parent_id AND im.kind IN ('poster')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT),
                CAST((SELECT im.id FROM images im WHERE im.item_id = i.show_id AND im.kind IN ('poster')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT), '') AS TEXT) AS poster_id,
       CAST(COALESCE(CAST((SELECT im.id FROM images im WHERE im.item_id = i.id AND im.kind IN ('backdrop', 'still')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT),
                CAST((SELECT im.id FROM images im WHERE im.item_id = i.show_id AND im.kind IN ('backdrop', 'still')
                      ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT), '') AS TEXT) AS backdrop_id
FROM items i
LEFT JOIN user_item_data u ON u.item_id = i.id AND u.user_id = sqlc.arg(user_id)
JOIN collection_items ci ON ci.item_id = i.id
WHERE ci.collection_id = sqlc.arg(collection_id) AND i.available = TRUE
  -- Viewer access: admins see everything; others their libraries, within their age limit.
  AND EXISTS (SELECT 1 FROM users v WHERE v.id = sqlc.arg(user_id)
        AND (v.role IN ('owner', 'admin') OR (
             (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
                                                WHERE vl.user_id = v.id AND vl.library_id = i.library_id))
             AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i.show_id, i.id)),
                    CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age))))
ORDER BY COALESCE(i.premiere_date, ''), COALESCE(i.year, 0), i.sort_title, i.id;
