-- name: InsertVersion :exec
INSERT INTO media_versions (id, item_id, version_key, edition, label, created_at)
VALUES (sqlc.arg(id), sqlc.arg(item_id), sqlc.arg(version_key), sqlc.arg(edition), sqlc.arg(label), sqlc.arg(created_at));

-- name: GetVersion :one
SELECT * FROM media_versions WHERE id = sqlc.arg(id);

-- name: GetVersionByKey :one
SELECT * FROM media_versions WHERE item_id = sqlc.arg(item_id) AND version_key = sqlc.arg(version_key);

-- name: UpdateVersionMedia :exec
UPDATE media_versions
SET label = sqlc.arg(label), container = sqlc.arg(container), duration_ms = sqlc.narg(duration_ms),
    bitrate = sqlc.narg(bitrate), width = sqlc.narg(width), height = sqlc.narg(height),
    video_codec = sqlc.arg(video_codec), audio_codec = sqlc.arg(audio_codec), hdr_format = sqlc.arg(hdr_format)
WHERE id = sqlc.arg(id);

-- name: ListVersionsByItem :many
SELECT * FROM media_versions WHERE item_id = sqlc.arg(item_id)
ORDER BY COALESCE(height, 0) DESC, created_at, id;

-- name: DeleteVersion :exec
DELETE FROM media_versions WHERE id = sqlc.arg(id);

-- name: CountFilesInVersion :one
SELECT COUNT(*) FROM media_files WHERE version_id = sqlc.arg(version_id);

-- name: CountVersionsInItem :one
SELECT COUNT(*) FROM media_versions WHERE item_id = sqlc.arg(item_id);

-- name: InsertFile :exec
INSERT INTO media_files (id, version_id, library_id, part_index, path, size, mtime, content_hash, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(version_id), sqlc.arg(library_id), sqlc.arg(part_index), sqlc.arg(path),
        sqlc.arg(size), sqlc.arg(mtime), sqlc.arg(content_hash), sqlc.arg(created_at), sqlc.arg(updated_at));

-- name: GetFile :one
SELECT * FROM media_files WHERE id = sqlc.arg(id);

-- name: ListFilesByLibrary :many
SELECT * FROM media_files WHERE library_id = sqlc.arg(library_id) ORDER BY path;

-- name: ListFilesByVersion :many
SELECT * FROM media_files WHERE version_id = sqlc.arg(version_id) ORDER BY part_index, path;

-- name: FindMissingFileByHash :one
SELECT * FROM media_files
WHERE library_id = sqlc.arg(library_id) AND content_hash = sqlc.arg(content_hash) AND size = sqlc.arg(size)
  AND missing_since IS NOT NULL
ORDER BY missing_since DESC, id
LIMIT 1;

-- name: UpdateFileStat :exec
UPDATE media_files
SET size = sqlc.arg(size), mtime = sqlc.arg(mtime), content_hash = sqlc.arg(content_hash),
    missing_since = NULL, updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: UpdateFileProbe :exec
UPDATE media_files
SET container = sqlc.arg(container), duration_ms = sqlc.narg(duration_ms), bitrate = sqlc.narg(bitrate),
    probe = sqlc.arg(probe), probe_error = sqlc.arg(probe_error), probed_at = sqlc.arg(probed_at),
    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: MoveFile :exec
UPDATE media_files
SET path = sqlc.arg(path), version_id = sqlc.arg(version_id), part_index = sqlc.arg(part_index),
    mtime = sqlc.arg(mtime), missing_since = NULL, updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: MarkFileMissing :exec
UPDATE media_files SET missing_since = sqlc.arg(missing_since), updated_at = sqlc.arg(missing_since)
WHERE id = sqlc.arg(id) AND missing_since IS NULL;

-- name: ClearFileMissing :exec
UPDATE media_files SET missing_since = NULL, updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND missing_since IS NOT NULL;

-- name: DeleteStreamsByFile :exec
DELETE FROM media_streams WHERE file_id = sqlc.arg(file_id);

-- name: InsertStream :exec
INSERT INTO media_streams (id, file_id, stream_index, kind, codec, profile, level, language, title,
                           is_default, is_forced, is_external, external_path, width, height, frame_rate,
                           pix_fmt, bit_depth, color_transfer, color_primaries, hdr_format, dv_profile,
                           channels, channel_layout, sample_rate, bitrate)
VALUES (sqlc.arg(id), sqlc.arg(file_id), sqlc.arg(stream_index), sqlc.arg(kind), sqlc.arg(codec),
        sqlc.arg(profile), sqlc.narg(level), sqlc.arg(language), sqlc.arg(title), sqlc.arg(is_default),
        sqlc.arg(is_forced), sqlc.arg(is_external), sqlc.arg(external_path), sqlc.narg(width),
        sqlc.narg(height), sqlc.narg(frame_rate), sqlc.arg(pix_fmt), sqlc.narg(bit_depth),
        sqlc.arg(color_transfer), sqlc.arg(color_primaries), sqlc.arg(hdr_format), sqlc.narg(dv_profile),
        sqlc.narg(channels), sqlc.arg(channel_layout), sqlc.narg(sample_rate), sqlc.narg(bitrate));

-- name: GetStream :one
SELECT * FROM media_streams WHERE id = sqlc.arg(id);

-- name: ListStreamsByFile :many
SELECT * FROM media_streams WHERE file_id = sqlc.arg(file_id)
ORDER BY is_external, stream_index, external_path, id;

-- name: DeleteChaptersByFile :exec
DELETE FROM chapters WHERE file_id = sqlc.arg(file_id);

-- name: InsertChapter :exec
INSERT INTO chapters (id, file_id, idx, start_ms, end_ms, title)
VALUES (sqlc.arg(id), sqlc.arg(file_id), sqlc.arg(idx), sqlc.arg(start_ms), sqlc.arg(end_ms), sqlc.arg(title));

-- name: ListChaptersByFile :many
SELECT * FROM chapters WHERE file_id = sqlc.arg(file_id) ORDER BY idx;

-- name: ListExternalSubtitlePaths :many
SELECT s.file_id, s.external_path
FROM media_streams s JOIN media_files f ON f.id = s.file_id
WHERE f.library_id = sqlc.arg(library_id) AND s.is_external = TRUE
ORDER BY s.file_id, s.external_path;

-- name: DeleteMissingFiles :execrows
DELETE FROM media_files WHERE library_id = sqlc.arg(library_id) AND missing_since IS NOT NULL;

-- name: DeleteEmptyVersions :execrows
DELETE FROM media_versions
WHERE item_id IN (SELECT i.id FROM items i WHERE i.library_id = sqlc.arg(library_id))
  AND NOT EXISTS (SELECT 1 FROM media_files f WHERE f.version_id = media_versions.id);
