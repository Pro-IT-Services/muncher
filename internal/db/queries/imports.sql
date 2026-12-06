-- name: InsertImportRun :exec
INSERT INTO import_runs (id, source_kind, source_key, label, settings, state, report, error, job_id, created_by,
                         created_at, updated_at, finished_at)
VALUES (sqlc.arg(id), sqlc.arg(source_kind), sqlc.arg(source_key), sqlc.arg(label), sqlc.arg(settings),
        sqlc.arg(state), sqlc.arg(report), sqlc.arg(error), sqlc.arg(job_id), sqlc.narg(created_by),
        sqlc.arg(created_at), sqlc.arg(updated_at), sqlc.narg(finished_at));

-- name: GetImportRun :one
SELECT * FROM import_runs WHERE id = sqlc.arg(id);

-- name: ListImportRuns :many
SELECT * FROM import_runs ORDER BY created_at DESC, id DESC LIMIT sqlc.arg(lim);

-- name: UpdateImportRun :execrows
UPDATE import_runs SET source_key = sqlc.arg(source_key), label = sqlc.arg(label), settings = sqlc.arg(settings),
  state = sqlc.arg(state), report = sqlc.arg(report), error = sqlc.arg(error), job_id = sqlc.arg(job_id),
  updated_at = sqlc.arg(updated_at), finished_at = sqlc.narg(finished_at)
WHERE id = sqlc.arg(id);

-- name: SetImportRunJob :execrows
-- Only while the run waits for its job: a job that already ended keeps its result.
UPDATE import_runs SET job_id = sqlc.arg(job_id)
WHERE id = sqlc.arg(id) AND state IN ('previewing', 'applying');

-- name: ListBusyImportRuns :many
SELECT * FROM import_runs WHERE state IN ('previewing', 'applying') ORDER BY created_at, id;

-- name: DeleteImportRun :execrows
DELETE FROM import_runs WHERE id = sqlc.arg(id);

-- name: GetImportLink :one
SELECT playlist_id FROM import_links
WHERE source_key = sqlc.arg(source_key) AND source_playlist = sqlc.arg(source_playlist) AND user_id = sqlc.arg(user_id);

-- name: UpsertImportLink :exec
INSERT INTO import_links (source_key, source_playlist, user_id, playlist_id, updated_at)
VALUES (sqlc.arg(source_key), sqlc.arg(source_playlist), sqlc.arg(user_id), sqlc.arg(playlist_id), sqlc.arg(updated_at))
ON CONFLICT (source_key, source_playlist, user_id) DO UPDATE SET playlist_id = excluded.playlist_id,
  updated_at = excluded.updated_at;

-- name: CountImportLinks :one
SELECT COUNT(*) FROM import_links WHERE source_key = sqlc.arg(source_key);

-- name: ImportCatalogItems :many
-- Every movie, show, episode and song, for matching imported titles.
SELECT id, kind, title, original_title, year, show_id, parent_index_number, index_number, index_number_end, runtime_ms
FROM items WHERE kind IN ('movie', 'show', 'episode', 'track')
ORDER BY id;

-- name: ImportCatalogExternalIDs :many
SELECT e.item_id, e.provider, e.external_id FROM item_external_ids e
JOIN items i ON i.id = e.item_id
WHERE i.kind IN ('movie', 'show', 'episode', 'track')
  AND e.provider IN ('tmdb', 'imdb', 'tvdb', 'musicbrainz')
ORDER BY e.item_id, e.provider;

-- name: ImportCatalogPaths :many
SELECT v.item_id, f.path FROM media_files f
JOIN media_versions v ON v.id = f.version_id
JOIN items i ON i.id = v.item_id
WHERE i.kind IN ('movie', 'episode', 'track')
ORDER BY f.path;

-- name: AddImportRating :execrows
-- A thumb only where the person has none (one given meanwhile stays).
INSERT INTO user_ratings (user_id, item_id, rating, updated_at)
VALUES (sqlc.arg(user_id), sqlc.arg(item_id), sqlc.arg(rating), sqlc.arg(updated_at))
ON CONFLICT (user_id, item_id) DO NOTHING;
