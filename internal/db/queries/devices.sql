-- name: InsertDevice :exec
INSERT INTO devices (id, user_id, client_device_id, name, client, client_version, platform,
                     created_at, last_seen_at, last_ip)
VALUES (sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(client_device_id), sqlc.arg(name),
        sqlc.arg(client), sqlc.arg(client_version), sqlc.arg(platform),
        sqlc.arg(created_at), sqlc.arg(last_seen_at), sqlc.arg(last_ip));

-- name: UpdateDeviceSeen :exec
UPDATE devices
SET name = sqlc.arg(name), client = sqlc.arg(client), client_version = sqlc.arg(client_version),
    platform = sqlc.arg(platform), last_seen_at = sqlc.arg(last_seen_at), last_ip = sqlc.arg(last_ip)
WHERE id = sqlc.arg(id);

-- name: GetDevice :one
SELECT * FROM devices WHERE id = sqlc.arg(id);

-- name: GetDeviceByClientID :one
SELECT * FROM devices WHERE user_id = sqlc.arg(user_id) AND client_device_id = sqlc.arg(client_device_id);

-- name: ListDevicesByUser :many
SELECT * FROM devices WHERE user_id = sqlc.arg(user_id) ORDER BY last_seen_at DESC, id;

-- name: DeleteDevice :execrows
DELETE FROM devices WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);
