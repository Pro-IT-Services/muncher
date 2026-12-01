-- Background job queue and recurring tasks.

-- +goose Up
CREATE TABLE jobs (
  id           TEXT PRIMARY KEY,
  kind         TEXT NOT NULL,
  payload      TEXT NOT NULL DEFAULT '{}',
  state        TEXT NOT NULL CHECK (state IN ('queued', 'running', 'succeeded', 'failed', 'cancelled')),
  priority     INTEGER NOT NULL DEFAULT 0,
  run_at       INTEGER NOT NULL,
  attempts     INTEGER NOT NULL DEFAULT 0,
  max_attempts INTEGER NOT NULL DEFAULT 3,
  last_error   TEXT NOT NULL DEFAULT '',
  dedupe_key   TEXT,
  locked_by    TEXT,
  progress     REAL NOT NULL DEFAULT 0,
  created_at   INTEGER NOT NULL,
  started_at   INTEGER,
  finished_at  INTEGER
);
CREATE INDEX jobs_ready ON jobs (state, kind, run_at);
CREATE INDEX jobs_created ON jobs (created_at);
-- At most one queued or running job per dedupe key.
CREATE UNIQUE INDEX jobs_dedupe ON jobs (dedupe_key)
  WHERE dedupe_key IS NOT NULL AND state IN ('queued', 'running');

CREATE TABLE scheduled_tasks (
  key         TEXT PRIMARY KEY,
  interval_ms INTEGER NOT NULL CHECK (interval_ms > 0),
  enabled     INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
  next_run_at INTEGER NOT NULL,
  last_run_at INTEGER
);

-- +goose Down
DROP TABLE scheduled_tasks;
DROP TABLE jobs;
