-- name: UpsertItemFeedback :exec
INSERT INTO user_item_feedback (user_id, item_id, feedback, created_at)
VALUES (sqlc.arg(user_id), sqlc.arg(item_id), sqlc.arg(feedback), sqlc.arg(created_at))
ON CONFLICT (user_id, item_id) DO UPDATE SET feedback = excluded.feedback, created_at = excluded.created_at;

-- name: DeleteItemFeedback :exec
DELETE FROM user_item_feedback WHERE user_id = sqlc.arg(user_id) AND item_id = sqlc.arg(item_id);

-- name: ListItemFeedback :many
SELECT item_id, feedback, created_at FROM user_item_feedback
WHERE user_id = sqlc.arg(user_id)
ORDER BY created_at DESC, item_id;
