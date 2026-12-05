-- name: CreateUser :exec
INSERT INTO users (id, username, username_norm, display_name, password_hash, role,
                   is_disabled, max_content_rating, prefs, created_at, all_libraries, max_age, block_unrated)
VALUES (sqlc.arg(id), sqlc.arg(username), sqlc.arg(username_norm), sqlc.arg(display_name),
        sqlc.arg(password_hash), sqlc.arg(role), sqlc.arg(is_disabled),
        sqlc.narg(max_content_rating), sqlc.arg(prefs), sqlc.arg(created_at),
        sqlc.arg(all_libraries), sqlc.narg(max_age), sqlc.arg(block_unrated));

-- name: UpdateUser :execrows
UPDATE users SET display_name = sqlc.arg(display_name), role = sqlc.arg(role), is_disabled = sqlc.arg(is_disabled),
                 max_content_rating = sqlc.narg(max_content_rating), max_age = sqlc.narg(max_age),
                 block_unrated = sqlc.arg(block_unrated), all_libraries = sqlc.arg(all_libraries)
WHERE id = sqlc.arg(id);

-- name: SetUserDisplayName :exec
UPDATE users SET display_name = sqlc.arg(display_name) WHERE id = sqlc.arg(id);

-- name: SetUserPrefs :exec
UPDATE users SET prefs = sqlc.arg(prefs) WHERE id = sqlc.arg(id);

-- name: DeleteUser :execrows
DELETE FROM users WHERE id = sqlc.arg(id);

-- name: DeleteUserLibraries :exec
DELETE FROM user_libraries WHERE user_id = sqlc.arg(user_id);

-- name: InsertUserLibrary :exec
INSERT INTO user_libraries (user_id, library_id) VALUES (sqlc.arg(user_id), sqlc.arg(library_id)) ON CONFLICT DO NOTHING;

-- name: ListUserLibraries :many
SELECT library_id FROM user_libraries WHERE user_id = sqlc.arg(user_id) ORDER BY library_id;

-- name: LibraryVisible :one
SELECT COUNT(*) FROM users v
WHERE v.id = sqlc.arg(user_id)
  AND (v.role IN ('owner', 'admin') OR v.all_libraries = TRUE
       OR EXISTS (SELECT 1 FROM user_libraries vl WHERE vl.user_id = v.id AND vl.library_id = sqlc.arg(library_id)));

-- name: ItemVisible :one
-- The same rule as the card queries, for one item of any kind.
SELECT COUNT(*) FROM items i
WHERE i.id = sqlc.arg(item_id)
  AND EXISTS (SELECT 1 FROM users v WHERE v.id = sqlc.arg(user_id)
        AND (v.role IN ('owner', 'admin') OR (
             (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
                                                WHERE vl.user_id = v.id AND vl.library_id = i.library_id))
             AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i.show_id, i.id)),
                    CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age))));

-- name: UsersSeeingItem :many
-- Enabled users who may see an item (for notifications).
SELECT v.id FROM users v, items i
WHERE i.id = sqlc.arg(item_id) AND v.is_disabled = FALSE
  AND (v.role IN ('owner', 'admin') OR (
       (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
                                          WHERE vl.user_id = v.id AND vl.library_id = i.library_id))
       AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i.show_id, i.id)),
              CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age)))
ORDER BY v.id;

-- name: GetUserByID :one
SELECT * FROM users WHERE id = sqlc.arg(id);

-- name: GetUserByUsernameNorm :one
SELECT * FROM users WHERE username_norm = sqlc.arg(username_norm);

-- name: ListUsers :many
SELECT * FROM users ORDER BY username_norm;

-- name: CountUsers :one
SELECT COUNT(*) FROM users;

-- name: CountUsersByRole :one
SELECT COUNT(*) FROM users WHERE role = sqlc.arg(role);

-- name: SetUserLastLogin :exec
UPDATE users SET last_login_at = sqlc.arg(last_login_at) WHERE id = sqlc.arg(id);

-- name: SetUserPasswordHash :execrows
UPDATE users SET password_hash = sqlc.arg(password_hash) WHERE id = sqlc.arg(id);

-- name: SetUserLanguage :exec
UPDATE users SET language = sqlc.arg(language) WHERE id = sqlc.arg(id);

-- name: ListUserLanguages :many
SELECT DISTINCT language FROM users WHERE language <> '' AND is_disabled = FALSE ORDER BY language;

-- name: UpdateUserIf :execrows
-- Like UpdateUser, but only while role and disabled flag still hold the
-- values the change was authorized against.
UPDATE users SET display_name = sqlc.arg(display_name), role = sqlc.arg(role), is_disabled = sqlc.arg(is_disabled),
                 max_content_rating = sqlc.narg(max_content_rating), max_age = sqlc.narg(max_age),
                 block_unrated = sqlc.arg(block_unrated), all_libraries = sqlc.arg(all_libraries)
WHERE id = sqlc.arg(id) AND role = sqlc.arg(old_role) AND is_disabled = sqlc.arg(old_is_disabled);

-- name: SetUserLastLoginIfCredential :execrows
-- Stamps a sign-in only while the password hash it was checked against is
-- unchanged and the account enabled.
UPDATE users SET last_login_at = sqlc.arg(last_login_at)
WHERE id = sqlc.arg(id) AND password_hash = sqlc.arg(password_hash) AND NOT is_disabled;

-- name: GetUserTOTP :one
SELECT * FROM user_totp WHERE user_id = sqlc.arg(user_id);

-- name: UpsertUserTOTP :exec
INSERT INTO user_totp (user_id, secret, pending, enabled, last_step, recovery, updated_at)
VALUES (sqlc.arg(user_id), sqlc.arg(secret), sqlc.arg(pending), sqlc.arg(enabled), sqlc.arg(last_step), sqlc.arg(recovery), sqlc.arg(updated_at))
ON CONFLICT (user_id) DO UPDATE SET secret = excluded.secret, pending = excluded.pending, enabled = excluded.enabled,
  last_step = excluded.last_step, recovery = excluded.recovery, updated_at = excluded.updated_at;

-- name: UseUserTOTPStep :execrows
-- Records a code's time step; refuses a step already used (no replay).
UPDATE user_totp SET last_step = sqlc.arg(step) WHERE user_id = sqlc.arg(user_id) AND enabled AND last_step < sqlc.arg(step);

-- name: UseUserTOTPRecovery :execrows
-- Swaps the recovery list only if nobody else used a code meanwhile.
UPDATE user_totp SET recovery = sqlc.arg(recovery) WHERE user_id = sqlc.arg(user_id) AND enabled AND recovery = sqlc.arg(old_recovery);

-- name: DeleteUserTOTP :exec
DELETE FROM user_totp WHERE user_id = sqlc.arg(user_id);

-- name: ListTOTPEnabledUsers :many
SELECT user_id FROM user_totp WHERE enabled;

-- name: SetUserMaxQuality :exec
UPDATE users SET max_quality_home = sqlc.arg(max_quality_home), max_quality_away = sqlc.arg(max_quality_away) WHERE id = sqlc.arg(id);
