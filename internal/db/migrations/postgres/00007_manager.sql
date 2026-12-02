-- Manager: every change to media folders is a batch of journaled steps,
-- applied one by one, resumable after a crash and undoable. Equivalent to
-- the SQLite file.

-- +goose Up
CREATE TABLE operation_batches (
  id          uuid PRIMARY KEY,
  library_id  uuid NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
  kind        text NOT NULL CHECK (kind IN ('rename', 'export', 'subtitles')),
  state       text NOT NULL CHECK (state IN ('planned', 'running', 'done', 'failed', 'undoing', 'undone')),
  created_by  uuid REFERENCES users (id) ON DELETE SET NULL,
  summary     jsonb NOT NULL DEFAULT '{}',
  error       text NOT NULL DEFAULT '',
  created_at  bigint NOT NULL,
  finished_at bigint
);
CREATE INDEX operation_batches_library ON operation_batches (library_id, created_at);

CREATE TABLE file_operations (
  id       uuid PRIMARY KEY,
  batch_id uuid NOT NULL REFERENCES operation_batches (id) ON DELETE CASCADE,
  seq      integer NOT NULL,
  op       text NOT NULL CHECK (op IN ('mkdir', 'move', 'write', 'trash', 'rmdir')),
  src      text NOT NULL DEFAULT '',
  dst      text NOT NULL DEFAULT '',
  staged   text NOT NULL DEFAULT '',
  backup   text NOT NULL DEFAULT '',
  item_id  uuid,
  state    text NOT NULL CHECK (state IN ('planned', 'done', 'skipped', 'failed', 'undone')),
  error    text NOT NULL DEFAULT '',
  done_at  bigint,
  UNIQUE (batch_id, seq)
);

-- +goose Down
DROP TABLE file_operations;
DROP TABLE operation_batches;
