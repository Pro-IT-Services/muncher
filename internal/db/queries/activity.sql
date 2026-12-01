-- name: InsertActivity :exec
INSERT INTO activity_log (id, at, user_id, severity, kind, message, data)
VALUES (sqlc.arg(id), sqlc.arg(at), sqlc.narg(user_id), sqlc.arg(severity), sqlc.arg(kind),
        sqlc.arg(message), sqlc.arg(data));

-- name: ListActivity :many
SELECT * FROM activity_log ORDER BY at DESC, id DESC LIMIT sqlc.arg(row_limit);
