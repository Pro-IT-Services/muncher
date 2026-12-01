-- name: InsertJob :exec
INSERT INTO jobs (id, kind, payload, state, priority, run_at, max_attempts, dedupe_key, created_at)
VALUES (sqlc.arg(id), sqlc.arg(kind), sqlc.arg(payload), 'queued', sqlc.arg(priority), sqlc.arg(run_at),
        sqlc.arg(max_attempts), sqlc.narg(dedupe_key), sqlc.arg(created_at));

-- name: GetJob :one
SELECT * FROM jobs WHERE id = sqlc.arg(id);

-- name: GetActiveJobByDedupe :one
SELECT * FROM jobs
WHERE dedupe_key = sqlc.arg(dedupe_key) AND state IN ('queued', 'running');

-- ClaimJob takes the next due job of one kind. The outer state check makes a
-- lost race update nothing instead of claiming a job twice.
-- name: ClaimJob :one
UPDATE jobs
SET state = 'running', locked_by = sqlc.arg(locked_by), started_at = sqlc.arg(now),
    attempts = attempts + 1, progress = 0
WHERE id = (
    SELECT j.id FROM jobs j
    WHERE j.state = 'queued' AND j.kind = sqlc.arg(kind) AND j.run_at <= sqlc.arg(now)
    ORDER BY j.priority DESC, j.run_at, j.id
    LIMIT 1
  )
  AND state = 'queued'
RETURNING *;

-- name: CompleteJob :execrows
UPDATE jobs SET state = 'succeeded', progress = 1, finished_at = sqlc.arg(finished_at), locked_by = NULL
WHERE id = sqlc.arg(id) AND state = 'running';

-- name: RetryJob :execrows
UPDATE jobs SET state = 'queued', run_at = sqlc.arg(run_at), last_error = sqlc.arg(last_error), locked_by = NULL
WHERE id = sqlc.arg(id) AND state = 'running';

-- name: FailJob :execrows
UPDATE jobs SET state = 'failed', last_error = sqlc.arg(last_error), finished_at = sqlc.arg(finished_at),
                locked_by = NULL
WHERE id = sqlc.arg(id) AND state = 'running';

-- name: CancelJob :execrows
UPDATE jobs SET state = 'cancelled', finished_at = sqlc.arg(finished_at), locked_by = NULL
WHERE id = sqlc.arg(id) AND state IN ('queued', 'running');

-- name: SetJobProgress :exec
UPDATE jobs SET progress = sqlc.arg(progress) WHERE id = sqlc.arg(id) AND state = 'running';

-- Requeue jobs left running by a previous process (single instance only).
-- name: RequeueRunningJobs :execrows
UPDATE jobs SET state = 'queued', locked_by = NULL WHERE state = 'running';

-- name: ListJobs :many
SELECT * FROM jobs ORDER BY created_at DESC, id DESC LIMIT sqlc.arg(row_limit);

-- name: DeleteFinishedJobsBefore :execrows
DELETE FROM jobs
WHERE state IN ('succeeded', 'failed', 'cancelled') AND finished_at < sqlc.arg(before);

-- name: EnsureScheduledTask :exec
INSERT INTO scheduled_tasks (key, interval_ms, enabled, next_run_at)
VALUES (sqlc.arg(key), sqlc.arg(interval_ms), sqlc.arg(enabled), sqlc.arg(next_run_at))
ON CONFLICT (key) DO NOTHING;

-- name: ListScheduledTasks :many
SELECT * FROM scheduled_tasks ORDER BY key;

-- name: GetScheduledTask :one
SELECT * FROM scheduled_tasks WHERE key = sqlc.arg(key);

-- name: MarkScheduledTaskRun :exec
UPDATE scheduled_tasks SET last_run_at = sqlc.arg(last_run_at), next_run_at = sqlc.arg(next_run_at)
WHERE key = sqlc.arg(key);

-- name: UpdateScheduledTask :execrows
UPDATE scheduled_tasks SET interval_ms = sqlc.arg(interval_ms), enabled = sqlc.arg(enabled),
                           next_run_at = sqlc.arg(next_run_at)
WHERE key = sqlc.arg(key);
