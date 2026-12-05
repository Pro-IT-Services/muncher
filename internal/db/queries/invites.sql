-- name: InsertInvite :exec
INSERT INTO invites (id, code_hash, created_by, created_at, expires_at, max_uses, note, role,
                     all_libraries, max_age, block_unrated, can_download, can_request, require_2fa)
VALUES (sqlc.arg(id), sqlc.arg(code_hash), sqlc.narg(created_by), sqlc.arg(created_at), sqlc.arg(expires_at),
        sqlc.arg(max_uses), sqlc.arg(note), sqlc.arg(role), sqlc.arg(all_libraries), sqlc.narg(max_age),
        sqlc.arg(block_unrated), sqlc.narg(can_download), sqlc.narg(can_request), sqlc.arg(require_2fa));

-- name: InsertInviteLibrary :exec
INSERT INTO invite_libraries (invite_id, library_id) VALUES (sqlc.arg(invite_id), sqlc.arg(library_id))
ON CONFLICT DO NOTHING;

-- name: GetInvite :one
SELECT * FROM invites WHERE id = sqlc.arg(id);

-- name: GetInviteByHash :one
SELECT * FROM invites WHERE code_hash = sqlc.arg(code_hash);

-- name: ListInvites :many
SELECT * FROM invites ORDER BY created_at DESC, id DESC;

-- name: InviteLibraries :many
SELECT library_id FROM invite_libraries WHERE invite_id = sqlc.arg(invite_id) ORDER BY library_id;

-- name: ListInviteLibraries :many
SELECT invite_id, library_id FROM invite_libraries ORDER BY invite_id, library_id;

-- name: UseInvite :one
-- Counts one use of a usable invite and returns it; no row when it is
-- unknown, withdrawn, expired or used up. On PostgreSQL the row lock makes
-- a concurrent use wait and then re-check the conditions.
UPDATE invites SET uses = uses + 1
WHERE code_hash = sqlc.arg(code_hash) AND revoked_at IS NULL AND expires_at > sqlc.arg(now) AND uses < max_uses
RETURNING *;

-- name: RevokeInvite :execrows
UPDATE invites SET revoked_at = sqlc.arg(revoked_at) WHERE id = sqlc.arg(id) AND revoked_at IS NULL;

-- name: DeleteFinishedInvites :execrows
-- Invites that stopped working before `before`: expired, withdrawn, or used
-- up (by their last use; by when they were made if those accounts are gone).
-- Their uses go with them; the activity log keeps who joined.
DELETE FROM invites
WHERE expires_at < sqlc.arg(before)
   OR revoked_at < sqlc.arg(before)
   OR (uses >= max_uses AND created_at < sqlc.arg(before)
       AND NOT EXISTS (SELECT 1 FROM invite_uses iu WHERE iu.invite_id = invites.id AND iu.used_at >= sqlc.arg(before)));

-- name: AddInviteUse :exec
INSERT INTO invite_uses (invite_id, user_id, used_at) VALUES (sqlc.arg(invite_id), sqlc.arg(user_id), sqlc.arg(used_at));

-- name: ListInviteUses :many
SELECT iu.invite_id, iu.user_id, iu.used_at, u.username
FROM invite_uses iu JOIN users u ON u.id = iu.user_id
ORDER BY iu.used_at, iu.user_id;

-- name: HoldInviteMaker :execrows
-- Whether an invite's maker may still grant it: enabled, and the owner, or
-- (also_role 'admin') an admin. The no-op write takes the maker's row lock
-- for the rest of the transaction, so a demotion waits for it or, committed
-- first, makes this match no row.
UPDATE users SET role = role
WHERE id = sqlc.arg(id) AND NOT is_disabled AND (role = 'owner' OR role = sqlc.arg(also_role));

-- name: GetUserRights :one
SELECT * FROM user_rights WHERE user_id = sqlc.arg(user_id);

-- name: UpsertUserRights :exec
INSERT INTO user_rights (user_id, can_download, require_2fa, updated_at)
VALUES (sqlc.arg(user_id), sqlc.narg(can_download), sqlc.arg(require_2fa), sqlc.arg(updated_at))
ON CONFLICT (user_id) DO UPDATE SET can_download = excluded.can_download, require_2fa = excluded.require_2fa,
  updated_at = excluded.updated_at;

-- name: DeleteUserRights :exec
DELETE FROM user_rights WHERE user_id = sqlc.arg(user_id);
