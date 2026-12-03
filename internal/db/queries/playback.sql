-- Playback: markers, trickplay, play history.

-- name: UpsertMarker :exec
-- A detected or chapter marker never replaces one an admin set by hand.
INSERT INTO markers (id, version_id, kind, start_ms, end_ms, source, confidence, detail, created_at)
VALUES (sqlc.arg(id), sqlc.arg(version_id), sqlc.arg(kind), sqlc.arg(start_ms), sqlc.arg(end_ms), sqlc.arg(source),
        sqlc.arg(confidence), sqlc.arg(detail), sqlc.arg(created_at))
ON CONFLICT (version_id, kind) DO UPDATE SET
  start_ms = excluded.start_ms, end_ms = excluded.end_ms, source = excluded.source,
  confidence = excluded.confidence, detail = excluded.detail, created_at = excluded.created_at
WHERE markers.source <> 'manual' OR excluded.source = 'manual';

-- name: DeleteMarkersBySource :exec
DELETE FROM markers WHERE version_id = sqlc.arg(version_id) AND source = sqlc.arg(source);

-- name: DeleteMarker :exec
DELETE FROM markers WHERE version_id = sqlc.arg(version_id) AND kind = sqlc.arg(kind);

-- name: ListMarkers :many
SELECT * FROM markers WHERE version_id = sqlc.arg(version_id) ORDER BY start_ms, kind;

-- name: UpsertSegmentAnalysis :exec
INSERT INTO segment_analysis (version_id, signature, partners, result, analysed_at)
VALUES (sqlc.arg(version_id), sqlc.arg(signature), sqlc.arg(partners), sqlc.arg(result), sqlc.arg(analysed_at))
ON CONFLICT (version_id) DO UPDATE SET
  signature = excluded.signature, partners = excluded.partners, result = excluded.result, analysed_at = excluded.analysed_at;

-- name: GetSegmentAnalysis :one
SELECT * FROM segment_analysis WHERE version_id = sqlc.arg(version_id);

-- name: CountSegmentAnalysis :one
SELECT count(*) FROM segment_analysis;

-- name: UpsertTrickplay :exec
INSERT INTO trickplay (version_id, width, height, interval_ms, tile_cols, tile_rows, thumb_count, file_id, created_at)
VALUES (sqlc.arg(version_id), sqlc.arg(width), sqlc.arg(height), sqlc.arg(interval_ms), sqlc.arg(tile_cols),
        sqlc.arg(tile_rows), sqlc.arg(thumb_count), sqlc.arg(file_id), sqlc.arg(created_at))
ON CONFLICT (version_id, width) DO UPDATE SET
  height = excluded.height, interval_ms = excluded.interval_ms, tile_cols = excluded.tile_cols,
  tile_rows = excluded.tile_rows, thumb_count = excluded.thumb_count, file_id = excluded.file_id,
  created_at = excluded.created_at;

-- name: ListTrickplay :many
SELECT * FROM trickplay WHERE version_id = sqlc.arg(version_id) ORDER BY width;

-- name: DeleteTrickplay :exec
DELETE FROM trickplay WHERE version_id = sqlc.arg(version_id);

-- name: ListVersionsWithoutTrickplay :many
-- Versions of available items, newest first, that have no thumbnails yet.
SELECT v.id FROM media_versions v
JOIN items i ON i.id = v.item_id
WHERE i.available = TRUE AND v.duration_ms IS NOT NULL AND v.duration_ms > 0
  AND NOT EXISTS (SELECT 1 FROM trickplay t WHERE t.version_id = v.id)
ORDER BY v.created_at DESC, v.id
LIMIT sqlc.arg(row_limit);

-- name: InsertPlay :exec
INSERT INTO play_history (id, user_id, item_id, version_id, device_id, started_at, start_position_ms,
                          method, transcode_reasons, backend, client, ip)
VALUES (sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(item_id), sqlc.narg(version_id), sqlc.narg(device_id),
        sqlc.arg(started_at), sqlc.arg(start_position_ms), sqlc.arg(method), sqlc.arg(transcode_reasons),
        sqlc.arg(backend), sqlc.arg(client), sqlc.arg(ip));

-- name: StopPlay :exec
UPDATE play_history SET stopped_at = sqlc.arg(stopped_at), end_position_ms = sqlc.narg(end_position_ms),
                        backend = sqlc.arg(backend)
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id) AND stopped_at IS NULL;

-- name: ListPlays :many
SELECT * FROM play_history ORDER BY started_at DESC, id LIMIT sqlc.arg(row_limit);
