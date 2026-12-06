-- Queries whose SQL differs between dialects. Keep the SQLite twin in step.

-- Child counts: a show's or season's episodes, an album's tracks, an artist's albums.
-- name: ListCardsByIDs :many
SELECT i.id, i.kind, i.title, i.sort_title, i.year, i.runtime_ms, i.index_number, i.parent_index_number,
       i.added_at, i.show_id,
       COALESCE(u.played, FALSE) AS played,
       COALESCE(u.position_ms, 0) AS position_ms,
       (SELECT COUNT(*) FROM items e
         WHERE (e.parent_id = i.id AND e.kind IN ('episode', 'track', 'album')
                OR e.show_id = i.id AND i.kind = 'show' AND e.kind = 'episode') AND e.available = TRUE) AS episode_count,
       (SELECT COUNT(*) FROM items e
         WHERE (e.parent_id = i.id AND e.kind IN ('episode', 'track', 'album')
                OR e.show_id = i.id AND i.kind = 'show' AND e.kind = 'episode') AND e.available = TRUE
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
WHERE i.id = ANY(sqlc.arg(ids)::uuid[]) AND i.available = TRUE
  -- Viewer access: admins see everything; others their libraries, within their age limit.
  AND EXISTS (SELECT 1 FROM users v WHERE v.id = sqlc.arg(user_id)
        AND (v.role IN ('owner', 'admin') OR (
             (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
                                                WHERE vl.user_id = v.id AND vl.library_id = i.library_id))
             AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i.show_id, i.id)),
                    CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age))));

-- name: ListItemTranslations :many
SELECT item_id, language, title, overview, tagline FROM item_translations
WHERE item_id = ANY(sqlc.arg(ids)::uuid[])
ORDER BY item_id, language;

-- Header details of many titles at once (TV apps): the items the viewer may see,
-- each with its selected logo, a season's or episode's falling back to its show's.
-- name: ListItemSummaries :many
SELECT sqlc.embed(i),
       CAST(COALESCE(CAST((SELECT im.id FROM images im WHERE im.item_id = i.id AND im.kind = 'logo' AND im.is_selected = TRUE
                      ORDER BY im.sort_order, im.id LIMIT 1) AS TEXT),
                CAST((SELECT im.id FROM images im WHERE im.item_id = i.show_id AND im.kind = 'logo' AND im.is_selected = TRUE
                      ORDER BY im.sort_order, im.id LIMIT 1) AS TEXT), '') AS TEXT) AS logo_id
FROM items i
-- Viewer access (first, so that SQLite numbers user_id before the id list):
-- admins see everything; others their libraries, within their age limit.
WHERE EXISTS (SELECT 1 FROM users v WHERE v.id = sqlc.arg(user_id)
        AND (v.role IN ('owner', 'admin') OR (
             (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
                                                WHERE vl.user_id = v.id AND vl.library_id = i.library_id))
             AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i.show_id, i.id)),
                    CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age))))
  AND i.id = ANY(sqlc.arg(ids)::uuid[]);

-- name: ListGenresOfItems :many
SELECT it.item_id, t.name FROM item_tags it JOIN tags t ON t.id = it.tag_id
WHERE it.item_id = ANY(sqlc.arg(ids)::uuid[]) AND t.kind = 'genre'
ORDER BY it.item_id, t.name;

-- name: ListRatingsOfItems :many
SELECT item_id, source, value FROM item_ratings
WHERE item_id = ANY(sqlc.arg(ids)::uuid[])
ORDER BY item_id, source;
