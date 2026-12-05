-- Audio files: what the tags say about loudness and encoder padding.

-- The scan's word: replaces what was there.
-- name: UpsertFileAudio :exec
INSERT INTO file_audio (file_id, track_gain, track_peak, album_gain, album_peak, delay_samples, padding_samples, samples,
                        has_lyrics, sidecar_lyrics, updated_at)
VALUES (sqlc.arg(file_id), sqlc.narg(track_gain), sqlc.narg(track_peak), sqlc.narg(album_gain), sqlc.narg(album_peak),
        sqlc.narg(delay_samples), sqlc.narg(padding_samples), sqlc.narg(samples), sqlc.arg(has_lyrics),
        sqlc.arg(sidecar_lyrics), sqlc.arg(updated_at))
ON CONFLICT (file_id) DO UPDATE
SET track_gain = excluded.track_gain, track_peak = excluded.track_peak, album_gain = excluded.album_gain,
    album_peak = excluded.album_peak, delay_samples = excluded.delay_samples, padding_samples = excluded.padding_samples,
    samples = excluded.samples, has_lyrics = excluded.has_lyrics, sidecar_lyrics = excluded.sidecar_lyrics,
    updated_at = excluded.updated_at;

-- The background fill-in: never replaces a row a scan wrote.
-- name: InsertFileAudioIfMissing :exec
INSERT INTO file_audio (file_id, track_gain, track_peak, album_gain, album_peak, delay_samples, padding_samples, samples,
                        has_lyrics, sidecar_lyrics, updated_at)
VALUES (sqlc.arg(file_id), sqlc.narg(track_gain), sqlc.narg(track_peak), sqlc.narg(album_gain), sqlc.narg(album_peak),
        sqlc.narg(delay_samples), sqlc.narg(padding_samples), sqlc.narg(samples), sqlc.arg(has_lyrics),
        sqlc.arg(sidecar_lyrics), sqlc.arg(updated_at))
ON CONFLICT (file_id) DO NOTHING;

-- name: GetFileAudio :one
SELECT * FROM file_audio WHERE file_id = sqlc.arg(file_id);

-- name: SetFileAudioSidecar :exec
UPDATE file_audio SET sidecar_lyrics = sqlc.arg(sidecar_lyrics) WHERE file_id = sqlc.arg(file_id);

-- name: ListAudioSidecars :many
SELECT a.file_id, a.sidecar_lyrics
FROM file_audio a JOIN media_files f ON f.id = a.file_id
WHERE f.library_id = sqlc.arg(library_id);

-- Probed song files that were never read for their audio details.
-- name: ListFilesWithoutAudio :many
SELECT f.* FROM media_files f
JOIN libraries l ON l.id = f.library_id
WHERE l.kind = 'music' AND f.probed_at IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM file_audio a WHERE a.file_id = f.id)
ORDER BY f.id
LIMIT sqlc.arg(max_rows);
