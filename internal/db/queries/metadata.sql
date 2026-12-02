-- name: UpdateItemMetadata :exec
UPDATE items
SET title = sqlc.arg(title), sort_title = sqlc.arg(sort_title), original_title = sqlc.arg(original_title),
    year = sqlc.narg(year), premiere_date = sqlc.arg(premiere_date), overview = sqlc.arg(overview),
    tagline = sqlc.arg(tagline), content_rating = sqlc.arg(content_rating), content_age = sqlc.narg(content_age),
    community_rating = sqlc.narg(community_rating), status = sqlc.arg(status),
    original_language = sqlc.arg(original_language), runtime_ms = sqlc.narg(runtime_ms),
    locked_fields = sqlc.arg(locked_fields), match_state = sqlc.arg(match_state),
    search_text = sqlc.arg(search_text), metadata_refreshed_at = sqlc.narg(metadata_refreshed_at),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: SetItemSearchText :exec
UPDATE items SET search_text = sqlc.arg(search_text) WHERE id = sqlc.arg(id);

-- name: ListItemsMissingSearchText :many
SELECT id, title, original_title FROM items WHERE search_text = '' ORDER BY id LIMIT sqlc.arg(row_limit);

-- Items whose metadata should be fetched: never refreshed, or refreshed
-- before the cutoff. Seasons and episodes come with their show. Albums come
-- before artists, so an artist can use what its albums' lookups found.
-- name: ListItemsNeedingMetadata :many
SELECT i.id FROM items i
WHERE i.library_id = sqlc.arg(library_id) AND i.kind IN ('movie', 'show', 'album', 'artist', 'audiobook', 'book')
  AND (i.metadata_refreshed_at IS NULL OR i.metadata_refreshed_at < sqlc.arg(before)
    -- a show with new episodes
    OR (i.kind = 'show' AND EXISTS (SELECT 1 FROM items e WHERE e.show_id = i.id AND e.kind = 'episode'
        AND e.parent_index_number IS NOT NULL AND e.metadata_refreshed_at IS NULL)))
ORDER BY CASE WHEN i.kind = 'artist' THEN 1 ELSE 0 END, i.added_at DESC, i.id
LIMIT sqlc.arg(row_limit);

-- name: ListItemChildrenByKind :many
SELECT * FROM items WHERE parent_id = sqlc.arg(parent_id) ORDER BY COALESCE(index_number, 1000000), id;

-- name: ListShowEpisodes :many
SELECT * FROM items WHERE show_id = sqlc.arg(show_id) AND kind = 'episode'
ORDER BY COALESCE(parent_index_number, 0), COALESCE(index_number, 0), id;

-- External ids

-- name: UpsertExternalID :exec
INSERT INTO item_external_ids (item_id, provider, external_id)
VALUES (sqlc.arg(item_id), sqlc.arg(provider), sqlc.arg(external_id))
ON CONFLICT (item_id, provider) DO UPDATE SET external_id = excluded.external_id;

-- name: DeleteExternalIDs :exec
DELETE FROM item_external_ids WHERE item_id = sqlc.arg(item_id);

-- name: ListExternalIDs :many
SELECT provider, external_id FROM item_external_ids WHERE item_id = sqlc.arg(item_id) ORDER BY provider;

-- name: FindItemByExternalID :one
SELECT i.id FROM items i JOIN item_external_ids x ON x.item_id = i.id
WHERE i.library_id = sqlc.arg(library_id) AND i.kind = sqlc.arg(kind)
  AND x.provider = sqlc.arg(provider) AND x.external_id = sqlc.arg(external_id) AND i.id <> sqlc.arg(exclude_id)
ORDER BY i.added_at, i.id
LIMIT 1;

-- People

-- name: GetPersonByTmdb :one
SELECT * FROM people WHERE tmdb_id = sqlc.arg(tmdb_id);

-- name: GetPersonByNameNoTmdb :one
SELECT * FROM people WHERE name_norm = sqlc.arg(name_norm) AND tmdb_id IS NULL ORDER BY id LIMIT 1;

-- name: GetPerson :one
SELECT * FROM people WHERE id = sqlc.arg(id);

-- name: InsertPerson :exec
INSERT INTO people (id, name, name_norm, tmdb_id, imdb_id, birthday, biography, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(name), sqlc.arg(name_norm), sqlc.narg(tmdb_id), sqlc.arg(imdb_id),
        sqlc.arg(birthday), sqlc.arg(biography), sqlc.arg(created_at), sqlc.arg(updated_at));

-- name: UpdatePerson :exec
UPDATE people SET name = sqlc.arg(name), name_norm = sqlc.arg(name_norm), imdb_id = sqlc.arg(imdb_id),
                  birthday = sqlc.arg(birthday), biography = sqlc.arg(biography), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: DeleteItemPeople :exec
DELETE FROM item_people WHERE item_id = sqlc.arg(item_id);

-- name: InsertItemPerson :exec
INSERT INTO item_people (item_id, person_id, role, character, sort_order)
VALUES (sqlc.arg(item_id), sqlc.arg(person_id), sqlc.arg(role), sqlc.arg(character), sqlc.arg(sort_order))
ON CONFLICT (item_id, person_id, role) DO NOTHING;

-- name: ListItemPeople :many
SELECT p.id, p.name, ip.role, ip.character, ip.sort_order,
       CAST(COALESCE(CAST((SELECT im.id FROM images im WHERE im.person_id = p.id AND im.kind = 'profile'
                 ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT), '') AS TEXT) AS image_id
FROM item_people ip JOIN people p ON p.id = ip.person_id
WHERE ip.item_id = sqlc.arg(item_id)
ORDER BY CASE ip.role WHEN 'creator' THEN 0 WHEN 'director' THEN 1 WHEN 'actor' THEN 2 WHEN 'writer' THEN 3 ELSE 4 END,
         ip.sort_order, p.name;

-- name: DeleteOrphanPeople :execrows
DELETE FROM people WHERE NOT EXISTS (SELECT 1 FROM item_people ip WHERE ip.person_id = people.id);

-- Tags

-- name: GetTag :one
SELECT * FROM tags WHERE kind = sqlc.arg(kind) AND name_norm = sqlc.arg(name_norm);

-- name: InsertTag :exec
INSERT INTO tags (id, kind, name, name_norm) VALUES (sqlc.arg(id), sqlc.arg(kind), sqlc.arg(name), sqlc.arg(name_norm));

-- name: DeleteItemTagsOfKind :exec
DELETE FROM item_tags WHERE item_id = sqlc.arg(item_id)
  AND tag_id IN (SELECT t.id FROM tags t WHERE t.kind = sqlc.arg(kind));

-- name: InsertItemTag :exec
INSERT INTO item_tags (item_id, tag_id) VALUES (sqlc.arg(item_id), sqlc.arg(tag_id)) ON CONFLICT DO NOTHING;

-- name: ListItemTags :many
SELECT t.kind, t.name FROM item_tags it JOIN tags t ON t.id = it.tag_id
WHERE it.item_id = sqlc.arg(item_id) ORDER BY t.kind, t.name;

-- Genres counted by title: movies, shows, albums and books.
-- name: ListLibraryGenres :many
SELECT t.name, COUNT(*) AS items FROM tags t
JOIN item_tags it ON it.tag_id = t.id
JOIN items i ON i.id = it.item_id
WHERE t.kind = 'genre' AND i.library_id = sqlc.arg(library_id) AND i.kind IN ('movie', 'show', 'album', 'audiobook', 'book') AND i.available = TRUE
  -- Viewer access: admins see everything; others their libraries, within their age limit.
  AND EXISTS (SELECT 1 FROM users v WHERE v.id = sqlc.arg(user_id)
        AND (v.role IN ('owner', 'admin') OR (
             (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
                                                WHERE vl.user_id = v.id AND vl.library_id = i.library_id))
             AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i.show_id, i.id)),
                    CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age))))
GROUP BY t.name ORDER BY t.name;

-- Collections

-- name: GetCollectionByTmdb :one
SELECT * FROM collections WHERE library_id = sqlc.arg(library_id) AND tmdb_id = sqlc.arg(tmdb_id);

-- name: GetCollection :one
SELECT * FROM collections WHERE id = sqlc.arg(id);

-- name: InsertCollection :exec
INSERT INTO collections (id, library_id, title, sort_title, overview, tmdb_id, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(library_id), sqlc.arg(title), sqlc.arg(sort_title), sqlc.arg(overview),
        sqlc.arg(tmdb_id), sqlc.arg(created_at), sqlc.arg(updated_at));

-- name: UpdateCollection :exec
UPDATE collections SET title = sqlc.arg(title), sort_title = sqlc.arg(sort_title), overview = sqlc.arg(overview),
                       updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: DeleteItemCollections :exec
DELETE FROM collection_items WHERE item_id = sqlc.arg(item_id);

-- name: InsertCollectionItem :exec
INSERT INTO collection_items (collection_id, item_id) VALUES (sqlc.arg(collection_id), sqlc.arg(item_id))
ON CONFLICT DO NOTHING;

-- name: ListItemCollections :many
SELECT c.* FROM collections c JOIN collection_items ci ON ci.collection_id = c.id
WHERE ci.item_id = sqlc.arg(item_id) ORDER BY c.sort_title;

-- name: DeleteEmptyCollections :execrows
DELETE FROM collections WHERE NOT EXISTS (SELECT 1 FROM collection_items ci WHERE ci.collection_id = collections.id);

-- Images

-- name: DeleteItemImagesByProvider :exec
DELETE FROM images WHERE item_id = sqlc.arg(item_id) AND provider = sqlc.arg(provider);

-- name: DeletePersonImages :exec
DELETE FROM images WHERE person_id = sqlc.arg(person_id);

-- name: DeleteCollectionImages :exec
DELETE FROM images WHERE collection_id = sqlc.arg(collection_id);

-- name: InsertImage :exec
INSERT INTO images (id, item_id, person_id, collection_id, kind, source, url, path, provider, language,
                    width, height, is_selected, sort_order, created_at)
VALUES (sqlc.arg(id), sqlc.narg(item_id), sqlc.narg(person_id), sqlc.narg(collection_id), sqlc.arg(kind),
        sqlc.arg(source), sqlc.arg(url), sqlc.arg(path), sqlc.arg(provider), sqlc.arg(language),
        sqlc.narg(width), sqlc.narg(height), sqlc.arg(is_selected), sqlc.arg(sort_order), sqlc.arg(created_at));

-- name: GetImage :one
SELECT * FROM images WHERE id = sqlc.arg(id);

-- name: ListItemImages :many
SELECT * FROM images WHERE item_id = sqlc.arg(item_id) ORDER BY kind, is_selected DESC, sort_order, id;

-- name: ListPersonImages :many
SELECT * FROM images WHERE person_id = sqlc.arg(person_id) ORDER BY kind, is_selected DESC, sort_order, id;

-- name: ListCollectionImages :many
SELECT * FROM images WHERE collection_id = sqlc.arg(collection_id) ORDER BY kind, is_selected DESC, sort_order, id;

-- name: ClearSelectedImages :exec
UPDATE images SET is_selected = FALSE WHERE item_id = sqlc.arg(item_id) AND kind = sqlc.arg(kind);

-- name: SelectImage :exec
UPDATE images SET is_selected = TRUE WHERE id = sqlc.arg(id);

-- name: SetImagePath :exec
UPDATE images SET path = sqlc.arg(path) WHERE id = sqlc.arg(id);

-- name: SearchPeople :many
SELECT p.id, p.name,
       CAST(COALESCE(CAST((SELECT im.id FROM images im WHERE im.person_id = p.id AND im.kind = 'profile'
                 ORDER BY im.is_selected DESC, im.sort_order, im.id LIMIT 1) AS TEXT), '') AS TEXT) AS image_id,
       (SELECT COUNT(*) FROM item_people ip WHERE ip.person_id = p.id) AS credits
FROM people p
WHERE p.name_norm LIKE sqlc.arg(pattern)
  -- Only people in something the viewer may see.
  AND EXISTS (SELECT 1 FROM item_people ip JOIN items i ON i.id = ip.item_id
              WHERE ip.person_id = p.id AND i.available = TRUE
  -- Viewer access: admins see everything; others their libraries, within their age limit.
      AND EXISTS (SELECT 1 FROM users v WHERE v.id = sqlc.arg(user_id)
            AND (v.role IN ('owner', 'admin') OR (
                 (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
                                                    WHERE vl.user_id = v.id AND vl.library_id = i.library_id))
                 AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i.show_id, i.id)),
                        CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age)))))
ORDER BY credits DESC, p.name
LIMIT sqlc.arg(row_limit);

-- name: MoveVersions :exec
UPDATE media_versions SET item_id = sqlc.arg(to_item_id) WHERE item_id = sqlc.arg(from_item_id);

-- People credited in a library in one role (books: authors, narrators),
-- with how many available titles the viewer may see credit them.
-- name: ListLibraryPeople :many
SELECT p.id, p.name, COUNT(DISTINCT ip.item_id) AS credits,
       CAST(COALESCE(CAST((SELECT im.id FROM images im WHERE im.person_id = p.id AND im.kind = 'profile'
                           ORDER BY im.is_selected DESC, im.id LIMIT 1) AS TEXT), '') AS TEXT) AS image_id
FROM people p
JOIN item_people ip ON ip.person_id = p.id
JOIN items i ON i.id = ip.item_id
WHERE i.library_id = sqlc.arg(library_id) AND ip.role = sqlc.arg(role) AND i.available = TRUE
  AND EXISTS (SELECT 1 FROM users v WHERE v.id = sqlc.arg(user_id)
        AND (v.role IN ('owner', 'admin') OR (
             (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
                                                WHERE vl.user_id = v.id AND vl.library_id = i.library_id))
             AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i.show_id, i.id)),
                    CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age))))
GROUP BY p.id, p.name, p.name_norm
ORDER BY p.name_norm, p.id;

-- A library's collections (book series) with the available titles the
-- viewer may see, and the cover of the first of them.
-- name: ListLibraryCollections :many
SELECT c.id, c.title, COUNT(*) AS items,
       CAST(COALESCE(CAST((SELECT im.id FROM collection_items ci2
                           JOIN items i2 ON i2.id = ci2.item_id
                           JOIN images im ON im.item_id = i2.id AND im.kind = 'poster'
                           WHERE ci2.collection_id = c.id AND i2.available = TRUE
                             AND EXISTS (SELECT 1 FROM users v WHERE v.id = sqlc.arg(user_id)
                                 AND (v.role IN ('owner', 'admin') OR (
                                      (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
                                                                         WHERE vl.user_id = v.id AND vl.library_id = i2.library_id))
                                      AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i2.show_id, i2.id)),
                                             CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age))))
                           ORDER BY COALESCE(i2.index_number, 100000), im.is_selected DESC, im.id LIMIT 1) AS TEXT), '') AS TEXT) AS poster_id
FROM collections c
JOIN collection_items ci ON ci.collection_id = c.id
JOIN items i ON i.id = ci.item_id
WHERE c.library_id = sqlc.arg(library_id) AND i.available = TRUE
  AND EXISTS (SELECT 1 FROM users v WHERE v.id = sqlc.arg(user_id)
        AND (v.role IN ('owner', 'admin') OR (
             (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
                                                WHERE vl.user_id = v.id AND vl.library_id = i.library_id))
             AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i.show_id, i.id)),
                    CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age))))
GROUP BY c.id, c.title, c.sort_title
ORDER BY c.sort_title, c.id;
