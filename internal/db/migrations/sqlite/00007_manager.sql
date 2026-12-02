-- Manager: every change to media folders is a batch of journaled steps,
-- applied one by one, resumable after a crash and undoable.

-- +goose Up
CREATE TABLE operation_batches (
  id          TEXT PRIMARY KEY,
  library_id  TEXT NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
  kind        TEXT NOT NULL CHECK (kind IN ('rename', 'export', 'subtitles')),
  state       TEXT NOT NULL CHECK (state IN ('planned', 'running', 'done', 'failed', 'undoing', 'undone')),
  created_by  TEXT REFERENCES users (id) ON DELETE SET NULL,
  summary     TEXT NOT NULL DEFAULT '{}',
  error       TEXT NOT NULL DEFAULT '',
  created_at  INTEGER NOT NULL,
  finished_at INTEGER
);
CREATE INDEX operation_batches_library ON operation_batches (library_id, created_at);

CREATE TABLE file_operations (
  id       TEXT PRIMARY KEY,
  batch_id TEXT NOT NULL REFERENCES operation_batches (id) ON DELETE CASCADE,
  seq      INTEGER NOT NULL,
  op       TEXT NOT NULL CHECK (op IN ('mkdir', 'move', 'write', 'trash', 'rmdir')),
  src      TEXT NOT NULL DEFAULT '',
  dst      TEXT NOT NULL DEFAULT '',
  -- write: the staged content; any file it replaced is kept here for undo.
  staged   TEXT NOT NULL DEFAULT '',
  backup   TEXT NOT NULL DEFAULT '',
  item_id  TEXT,
  state    TEXT NOT NULL CHECK (state IN ('planned', 'done', 'skipped', 'failed', 'undone')),
  error    TEXT NOT NULL DEFAULT '',
  done_at  INTEGER,
  UNIQUE (batch_id, seq)
);

-- +goose Down
DROP TABLE file_operations;
DROP TABLE operation_batches;
