-- name: InsertLibrary :exec
INSERT INTO libraries (id, name, kind, write_mode, settings, sort_order, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(name), sqlc.arg(kind), sqlc.arg(write_mode), sqlc.arg(settings),
        sqlc.arg(sort_order), sqlc.arg(created_at), sqlc.arg(updated_at));

-- name: UpdateLibrary :execrows
UPDATE libraries SET name = sqlc.arg(name), settings = sqlc.arg(settings), write_mode = sqlc.arg(write_mode),
                     updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: DeleteLibrary :execrows
DELETE FROM libraries WHERE id = sqlc.arg(id);

-- name: GetLibrary :one
SELECT * FROM libraries WHERE id = sqlc.arg(id);

-- name: ListLibraries :many
SELECT * FROM libraries ORDER BY sort_order, name, id;

-- name: SetLibraryScanned :exec
UPDATE libraries SET last_scan_at = sqlc.arg(last_scan_at) WHERE id = sqlc.arg(id);

-- name: InsertLibraryPath :exec
INSERT INTO library_paths (id, library_id, path) VALUES (sqlc.arg(id), sqlc.arg(library_id), sqlc.arg(path));

-- name: DeleteLibraryPaths :exec
DELETE FROM library_paths WHERE library_id = sqlc.arg(library_id);

-- name: ListLibraryPaths :many
SELECT * FROM library_paths WHERE library_id = sqlc.arg(library_id) ORDER BY path;

-- name: ListAllLibraryPaths :many
SELECT * FROM library_paths ORDER BY path;

-- name: LibraryCounts :one
SELECT
  (SELECT COUNT(*) FROM items i WHERE i.library_id = sqlc.arg(library_id) AND i.kind = 'movie' AND i.available = TRUE) AS movies,
  (SELECT COUNT(*) FROM items i WHERE i.library_id = sqlc.arg(library_id) AND i.kind = 'show' AND i.available = TRUE) AS shows,
  (SELECT COUNT(*) FROM items i WHERE i.library_id = sqlc.arg(library_id) AND i.kind = 'episode' AND i.available = TRUE) AS episodes,
  (SELECT COUNT(*) FROM items i WHERE i.library_id = sqlc.arg(library_id) AND i.kind = 'artist' AND i.available = TRUE) AS artists,
  (SELECT COUNT(*) FROM items i WHERE i.library_id = sqlc.arg(library_id) AND i.kind = 'album' AND i.available = TRUE) AS albums,
  (SELECT COUNT(*) FROM items i WHERE i.library_id = sqlc.arg(library_id) AND i.kind = 'track' AND i.available = TRUE) AS tracks,
  (SELECT COUNT(*) FROM items i WHERE i.library_id = sqlc.arg(library_id) AND i.kind = 'photo' AND i.available = TRUE) AS photos,
  (SELECT COUNT(*) FROM items i WHERE i.library_id = sqlc.arg(library_id) AND i.kind = 'homevideo' AND i.available = TRUE) AS home_videos,
  (SELECT COUNT(*) FROM media_files f WHERE f.library_id = sqlc.arg(library_id)) AS files,
  (SELECT COUNT(*) FROM media_files f WHERE f.library_id = sqlc.arg(library_id) AND f.missing_since IS NOT NULL) AS missing_files;
