-- Manager: operation batches and their journal.

-- name: InsertBatch :exec
INSERT INTO operation_batches (id, library_id, kind, state, created_by, summary, created_at)
VALUES (sqlc.arg(id), sqlc.arg(library_id), sqlc.arg(kind), sqlc.arg(state), sqlc.narg(created_by),
        sqlc.arg(summary), sqlc.arg(created_at));

-- name: GetBatch :one
SELECT * FROM operation_batches WHERE id = sqlc.arg(id);

-- name: ListBatches :many
SELECT * FROM operation_batches WHERE library_id = sqlc.arg(library_id)
ORDER BY created_at DESC, id DESC LIMIT sqlc.arg(row_limit);

-- name: ListBatchesInState :many
SELECT * FROM operation_batches WHERE state = sqlc.arg(state) ORDER BY created_at, id;

-- name: SetBatchState :execrows
UPDATE operation_batches SET state = sqlc.arg(state), error = sqlc.arg(error), finished_at = sqlc.narg(finished_at)
WHERE id = sqlc.arg(id);

-- name: DeleteBatch :execrows
DELETE FROM operation_batches WHERE id = sqlc.arg(id) AND state = 'planned';

-- name: InsertFileOp :exec
INSERT INTO file_operations (id, batch_id, seq, op, src, dst, staged, backup, item_id, state)
VALUES (sqlc.arg(id), sqlc.arg(batch_id), sqlc.arg(seq), sqlc.arg(op), sqlc.arg(src), sqlc.arg(dst),
        sqlc.arg(staged), sqlc.arg(backup), sqlc.narg(item_id), sqlc.arg(state));

-- name: ListFileOps :many
SELECT * FROM file_operations WHERE batch_id = sqlc.arg(batch_id) ORDER BY seq;

-- name: SetFileOpState :exec
UPDATE file_operations SET state = sqlc.arg(state), error = sqlc.arg(error), backup = sqlc.arg(backup),
                           done_at = sqlc.narg(done_at)
WHERE id = sqlc.arg(id);

-- name: RepointFilePath :exec
-- After a move: the catalogue follows the file.
UPDATE media_files SET path = sqlc.arg(dst) WHERE path = sqlc.arg(src);

-- name: RepointStreamPath :exec
UPDATE media_streams SET external_path = sqlc.arg(dst) WHERE external_path = sqlc.arg(src);

-- name: RepointImagePath :exec
UPDATE images SET path = sqlc.arg(dst) WHERE path = sqlc.arg(src) AND source = 'local';

-- name: RepointFilePrefix :exec
-- After a folder moved: everything below it follows. Plain string
-- comparison, so file names with % or _ need no escaping.
UPDATE media_files SET path = CAST(sqlc.arg(dst_prefix) AS TEXT) || substr(path, length(CAST(sqlc.arg(src_prefix) AS TEXT)) + 1)
WHERE substr(path, 1, length(CAST(sqlc.arg(src_prefix) AS TEXT))) = CAST(sqlc.arg(src_prefix) AS TEXT);

-- name: RepointStreamPrefix :exec
UPDATE media_streams SET external_path = CAST(sqlc.arg(dst_prefix) AS TEXT) || substr(external_path, length(CAST(sqlc.arg(src_prefix) AS TEXT)) + 1)
WHERE substr(external_path, 1, length(CAST(sqlc.arg(src_prefix) AS TEXT))) = CAST(sqlc.arg(src_prefix) AS TEXT);

-- name: RepointImagePrefix :exec
UPDATE images SET path = CAST(sqlc.arg(dst_prefix) AS TEXT) || substr(path, length(CAST(sqlc.arg(src_prefix) AS TEXT)) + 1)
WHERE source = 'local' AND substr(path, 1, length(CAST(sqlc.arg(src_prefix) AS TEXT))) = CAST(sqlc.arg(src_prefix) AS TEXT);

-- name: ListLibraryTopItems :many
-- Every movie and show of a library, available or not (reports).
SELECT id FROM items WHERE library_id = sqlc.arg(library_id) AND kind IN ('movie', 'show') ORDER BY sort_title, id;
