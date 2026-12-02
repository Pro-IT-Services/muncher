-- name: DeleteItemTranslations :exec
DELETE FROM item_translations WHERE item_id = sqlc.arg(item_id);

-- name: InsertItemTranslation :exec
INSERT INTO item_translations (item_id, language, title, overview, tagline)
VALUES (sqlc.arg(item_id), sqlc.arg(language), sqlc.arg(title), sqlc.arg(overview), sqlc.arg(tagline));

-- name: DeleteTagTranslations :exec
DELETE FROM tag_translations
WHERE language = sqlc.arg(language) AND tag_id IN (SELECT id FROM tags WHERE kind = sqlc.arg(kind));

-- name: InsertTagTranslation :exec
INSERT INTO tag_translations (tag_id, language, name)
SELECT id, sqlc.arg(language), sqlc.arg(name) FROM tags WHERE kind = sqlc.arg(kind) AND name_norm = sqlc.arg(name_norm);

-- name: ListTagTranslations :many
SELECT t.name AS tag_name, tt.language, tt.name
FROM tag_translations tt JOIN tags t ON t.id = tt.tag_id
WHERE t.kind = sqlc.arg(kind)
ORDER BY t.name, tt.language;
