-- Requests, their targets and rules, issues and outside ratings.

-- Targets

-- name: InsertTarget :exec
INSERT INTO fulfil_targets (id, kind, name, base_url, secret_enc, is_4k, is_default, enabled, options, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(kind), sqlc.arg(name), sqlc.arg(base_url), sqlc.arg(secret_enc), sqlc.arg(is_4k),
        sqlc.arg(is_default), sqlc.arg(enabled), sqlc.arg(options), sqlc.arg(created_at), sqlc.arg(updated_at));

-- name: UpdateTarget :execrows
UPDATE fulfil_targets
SET name = sqlc.arg(name), base_url = sqlc.arg(base_url), secret_enc = sqlc.arg(secret_enc), is_4k = sqlc.arg(is_4k),
    is_default = sqlc.arg(is_default), enabled = sqlc.arg(enabled), options = sqlc.arg(options), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: ClearOtherDefaultTargets :exec
-- Only one default per kind and quality.
UPDATE fulfil_targets SET is_default = FALSE
WHERE kind = sqlc.arg(kind) AND is_4k = sqlc.arg(is_4k) AND id <> sqlc.arg(id);

-- name: DeleteTarget :execrows
DELETE FROM fulfil_targets WHERE id = sqlc.arg(id);

-- name: GetTarget :one
SELECT * FROM fulfil_targets WHERE id = sqlc.arg(id);

-- name: ListTargets :many
SELECT * FROM fulfil_targets ORDER BY kind, name, id;

-- Requests

-- name: InsertRequest :exec
INSERT INTO requests (id, requested_by, media_type, tmdb_id, tvdb_id, imdb_id, title, year, poster_path, is_4k, status,
                      note, decided_by, decided_at, target_id, target_options, item_id, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.narg(requested_by), sqlc.arg(media_type), sqlc.arg(tmdb_id), sqlc.narg(tvdb_id), sqlc.arg(imdb_id),
        sqlc.arg(title), sqlc.narg(year), sqlc.arg(poster_path), sqlc.arg(is_4k), sqlc.arg(status), sqlc.arg(note),
        sqlc.narg(decided_by), sqlc.narg(decided_at), sqlc.narg(target_id), sqlc.arg(target_options), sqlc.narg(item_id),
        sqlc.arg(created_at), sqlc.arg(updated_at));

-- name: GetRequest :one
SELECT r.*, CAST(COALESCE(u.display_name, '') AS TEXT) AS requester_name
FROM requests r LEFT JOIN users u ON u.id = r.requested_by
WHERE r.id = sqlc.arg(id);

-- name: ListRequests :many
-- status '' is every request; 'open' is every one still waiting for something.
SELECT r.*, CAST(COALESCE(u.display_name, '') AS TEXT) AS requester_name
FROM requests r LEFT JOIN users u ON u.id = r.requested_by
WHERE (CAST(sqlc.arg(user_filter) AS TEXT) = '' OR CAST(r.requested_by AS TEXT) = CAST(sqlc.arg(user_filter) AS TEXT))
  AND (CAST(sqlc.arg(status) AS TEXT) = '' OR r.status = CAST(sqlc.arg(status) AS TEXT)
       OR (CAST(sqlc.arg(status) AS TEXT) = 'open' AND r.status IN ('pending', 'approved', 'processing', 'partial', 'failed')))
  AND (CAST(sqlc.arg(media_type) AS TEXT) = '' OR r.media_type = CAST(sqlc.arg(media_type) AS TEXT))
  AND (CAST(sqlc.arg(tmdb_id) AS INTEGER) = 0 OR r.tmdb_id = CAST(sqlc.arg(tmdb_id) AS INTEGER))
ORDER BY r.created_at DESC, r.id DESC
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- name: CountRequests :one
SELECT COUNT(*) FROM requests r
WHERE (CAST(sqlc.arg(user_filter) AS TEXT) = '' OR CAST(r.requested_by AS TEXT) = CAST(sqlc.arg(user_filter) AS TEXT))
  AND (CAST(sqlc.arg(status) AS TEXT) = '' OR r.status = CAST(sqlc.arg(status) AS TEXT)
       OR (CAST(sqlc.arg(status) AS TEXT) = 'open' AND r.status IN ('pending', 'approved', 'processing', 'partial', 'failed')))
  AND (CAST(sqlc.arg(media_type) AS TEXT) = '' OR r.media_type = CAST(sqlc.arg(media_type) AS TEXT))
  AND (CAST(sqlc.arg(tmdb_id) AS INTEGER) = 0 OR r.tmdb_id = CAST(sqlc.arg(tmdb_id) AS INTEGER));

-- name: SetRequestStatus :execrows
UPDATE requests SET status = sqlc.arg(status), item_id = sqlc.narg(item_id), available_at = sqlc.narg(available_at),
                    updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: DecideRequest :execrows
UPDATE requests
SET status = sqlc.arg(status), decided_by = sqlc.narg(decided_by), decided_at = sqlc.narg(decided_at),
    decline_reason = sqlc.arg(decline_reason), target_id = sqlc.narg(target_id), target_options = sqlc.arg(target_options),
    is_4k = sqlc.arg(is_4k), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: SetRequestExternalIDs :exec
UPDATE requests SET tvdb_id = sqlc.narg(tvdb_id), imdb_id = sqlc.arg(imdb_id) WHERE id = sqlc.arg(id);

-- name: DeleteRequest :execrows
DELETE FROM requests WHERE id = sqlc.arg(id);

-- name: CountUserMovieRequestsSince :one
SELECT COUNT(*) FROM requests
WHERE requested_by = sqlc.arg(user_id) AND media_type = 'movie' AND status <> 'declined' AND created_at >= sqlc.arg(since);

-- name: CountUserSeasonsSince :one
SELECT COUNT(*) FROM request_seasons s JOIN requests r ON r.id = s.request_id
WHERE r.requested_by = sqlc.arg(user_id) AND r.media_type = 'show' AND s.status <> 'declined' AND r.created_at >= sqlc.arg(since);

-- name: InsertRequestSeason :exec
INSERT INTO request_seasons (request_id, season_number, status)
VALUES (sqlc.arg(request_id), sqlc.arg(season_number), sqlc.arg(status));

-- name: ListRequestSeasons :many
SELECT * FROM request_seasons WHERE request_id = sqlc.arg(request_id) ORDER BY season_number;

-- name: SetRequestSeasonStatus :exec
UPDATE request_seasons SET status = sqlc.arg(status)
WHERE request_id = sqlc.arg(request_id) AND season_number = sqlc.arg(season_number);

-- name: InsertFulfilment :exec
INSERT INTO request_fulfilments (id, request_id, target_id, target_name, external_ref, state, detail, last_error, created_at, last_checked_at)
VALUES (sqlc.arg(id), sqlc.arg(request_id), sqlc.narg(target_id), sqlc.arg(target_name), sqlc.arg(external_ref), sqlc.arg(state),
        sqlc.arg(detail), sqlc.arg(last_error), sqlc.arg(created_at), sqlc.narg(last_checked_at));

-- name: UpdateFulfilment :exec
UPDATE request_fulfilments
SET external_ref = sqlc.arg(external_ref), state = sqlc.arg(state), detail = sqlc.arg(detail), last_error = sqlc.arg(last_error),
    last_checked_at = sqlc.narg(last_checked_at)
WHERE id = sqlc.arg(id);

-- name: ListFulfilments :many
SELECT * FROM request_fulfilments WHERE request_id = sqlc.arg(request_id) ORDER BY created_at, id;

-- name: ItemsByExternalID :many
-- Movies or shows in any library with a provider id, for requests.
SELECT i.id, i.library_id, i.available,
       CAST(COALESCE((SELECT MAX(v.height) FROM media_versions v WHERE v.item_id = i.id), 0) AS BIGINT) AS max_height
FROM items i JOIN item_external_ids x ON x.item_id = i.id
WHERE x.provider = sqlc.arg(provider) AND x.external_id = sqlc.arg(external_id) AND i.kind = sqlc.arg(kind)
ORDER BY i.available DESC, i.added_at, i.id;

-- Rules

-- name: GetRequestRules :one
SELECT * FROM user_request_rules WHERE user_id = sqlc.arg(user_id);

-- name: UpsertRequestRules :exec
INSERT INTO user_request_rules (user_id, can_request, auto_approve, can_4k, movie_quota, movie_days, show_quota, show_days, updated_at)
VALUES (sqlc.arg(user_id), sqlc.narg(can_request), sqlc.narg(auto_approve), sqlc.narg(can_4k), sqlc.narg(movie_quota),
        sqlc.narg(movie_days), sqlc.narg(show_quota), sqlc.narg(show_days), sqlc.arg(updated_at))
ON CONFLICT (user_id) DO UPDATE
SET can_request = excluded.can_request, auto_approve = excluded.auto_approve, can_4k = excluded.can_4k,
    movie_quota = excluded.movie_quota, movie_days = excluded.movie_days, show_quota = excluded.show_quota,
    show_days = excluded.show_days, updated_at = excluded.updated_at;

-- name: DeleteRequestRules :exec
DELETE FROM user_request_rules WHERE user_id = sqlc.arg(user_id);

-- Issues

-- name: InsertIssue :exec
INSERT INTO issues (id, item_id, reported_by, kind, body, status, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(item_id), sqlc.narg(reported_by), sqlc.arg(kind), sqlc.arg(body), sqlc.arg(status),
        sqlc.arg(created_at), sqlc.arg(updated_at));

-- name: GetIssue :one
SELECT x.*, CAST(COALESCE(u.display_name, '') AS TEXT) AS reporter_name, i.title AS item_title, i.kind AS item_kind,
       CAST(COALESCE((SELECT s.title FROM items s WHERE s.id = i.show_id), '') AS TEXT) AS show_title,
       (SELECT COUNT(*) FROM issue_comments c WHERE c.issue_id = x.id) AS comment_count
FROM issues x JOIN items i ON i.id = x.item_id LEFT JOIN users u ON u.id = x.reported_by
WHERE x.id = sqlc.arg(id);

-- name: ListIssues :many
SELECT x.*, CAST(COALESCE(u.display_name, '') AS TEXT) AS reporter_name, i.title AS item_title, i.kind AS item_kind,
       CAST(COALESCE((SELECT s.title FROM items s WHERE s.id = i.show_id), '') AS TEXT) AS show_title,
       (SELECT COUNT(*) FROM issue_comments c WHERE c.issue_id = x.id) AS comment_count
FROM issues x JOIN items i ON i.id = x.item_id LEFT JOIN users u ON u.id = x.reported_by
WHERE (CAST(sqlc.arg(status) AS TEXT) = '' OR x.status = CAST(sqlc.arg(status) AS TEXT))
  AND (CAST(sqlc.arg(user_filter) AS TEXT) = '' OR CAST(x.reported_by AS TEXT) = CAST(sqlc.arg(user_filter) AS TEXT))
  AND (CAST(sqlc.arg(item_filter) AS TEXT) = '' OR CAST(x.item_id AS TEXT) = CAST(sqlc.arg(item_filter) AS TEXT)
       OR CAST(i.show_id AS TEXT) = CAST(sqlc.arg(item_filter) AS TEXT))
ORDER BY x.updated_at DESC, x.id DESC
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- name: SetIssueStatus :execrows
UPDATE issues SET status = sqlc.arg(status), resolved_by = sqlc.narg(resolved_by), resolved_at = sqlc.narg(resolved_at),
                  updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: TouchIssue :exec
UPDATE issues SET updated_at = sqlc.arg(updated_at) WHERE id = sqlc.arg(id);

-- name: DeleteIssue :execrows
DELETE FROM issues WHERE id = sqlc.arg(id);

-- name: InsertIssueComment :exec
INSERT INTO issue_comments (id, issue_id, user_id, body, created_at)
VALUES (sqlc.arg(id), sqlc.arg(issue_id), sqlc.narg(user_id), sqlc.arg(body), sqlc.arg(created_at));

-- name: ListIssueComments :many
SELECT c.*, CAST(COALESCE(u.display_name, '') AS TEXT) AS user_name
FROM issue_comments c LEFT JOIN users u ON u.id = c.user_id
WHERE c.issue_id = sqlc.arg(issue_id)
ORDER BY c.created_at, c.id;

-- Ratings

-- name: DeleteItemRatings :exec
DELETE FROM item_ratings WHERE item_id = sqlc.arg(item_id);

-- name: InsertItemRating :exec
INSERT INTO item_ratings (item_id, source, value, votes, updated_at)
VALUES (sqlc.arg(item_id), sqlc.arg(source), sqlc.arg(value), sqlc.narg(votes), sqlc.arg(updated_at));

-- name: ListItemRatings :many
SELECT * FROM item_ratings WHERE item_id = sqlc.arg(item_id) ORDER BY source;
