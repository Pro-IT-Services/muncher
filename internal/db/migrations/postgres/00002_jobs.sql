-- Background job queue and recurring tasks.

-- +goose Up
CREATE TABLE jobs (
  id           uuid PRIMARY KEY,
  kind         text NOT NULL,
  payload      jsonb NOT NULL DEFAULT '{}',
  state        text NOT NULL CHECK (state IN ('queued', 'running', 'succeeded', 'failed', 'cancelled')),
  priority     integer NOT NULL DEFAULT 0,
  run_at       bigint NOT NULL,
  attempts     integer NOT NULL DEFAULT 0,
  max_attempts integer NOT NULL DEFAULT 3,
  last_error   text NOT NULL DEFAULT '',
  dedupe_key   text,
  locked_by    text,
  progress     double precision NOT NULL DEFAULT 0,
  created_at   bigint NOT NULL,
  started_at   bigint,
  finished_at  bigint
);
CREATE INDEX jobs_ready ON jobs (state, kind, run_at);
CREATE INDEX jobs_created ON jobs (created_at);
-- At most one queued or running job per dedupe key.
CREATE UNIQUE INDEX jobs_dedupe ON jobs (dedupe_key)
  WHERE dedupe_key IS NOT NULL AND state IN ('queued', 'running');

CREATE TABLE scheduled_tasks (
  key         text PRIMARY KEY,
  interval_ms bigint NOT NULL CHECK (interval_ms > 0),
  enabled     boolean NOT NULL DEFAULT true,
  next_run_at bigint NOT NULL,
  last_run_at bigint
);

-- +goose Down
DROP TABLE scheduled_tasks;
DROP TABLE jobs;
