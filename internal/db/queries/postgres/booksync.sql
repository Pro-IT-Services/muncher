-- PostgreSQL only: SQLite's write transactions already run one at a time.

-- name: LockKOSyncProgress :exec
-- Serializes changes to one person's KOReader places until the transaction ends.
SELECT pg_advisory_xact_lock(hashtextextended('kosync_progress:' || sqlc.arg(user_id)::text, 0));
