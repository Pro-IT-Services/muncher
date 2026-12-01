-- Playback: intro and credits markers, seek preview thumbnails, and play
-- history with how each stream was delivered.

-- +goose Up
CREATE TABLE markers (
  id         TEXT PRIMARY KEY,
  version_id TEXT NOT NULL REFERENCES media_versions (id) ON DELETE CASCADE,
  kind       TEXT NOT NULL CHECK (kind IN ('intro', 'credits', 'recap', 'preview')),
  start_ms   INTEGER NOT NULL,
  end_ms     INTEGER NOT NULL,
  source     TEXT NOT NULL CHECK (source IN ('chapter', 'detected', 'manual')),
  created_at INTEGER NOT NULL,
  UNIQUE (version_id, kind)
);

-- Thumbnail sheets live in the cache; this records what was made.
CREATE TABLE trickplay (
  version_id  TEXT NOT NULL REFERENCES media_versions (id) ON DELETE CASCADE,
  width       INTEGER NOT NULL,
  height      INTEGER NOT NULL,
  interval_ms INTEGER NOT NULL,
  tile_cols   INTEGER NOT NULL,
  tile_rows   INTEGER NOT NULL,
  thumb_count INTEGER NOT NULL,
  file_id     TEXT NOT NULL REFERENCES media_files (id) ON DELETE CASCADE,
  created_at  INTEGER NOT NULL,
  PRIMARY KEY (version_id, width)
);

CREATE TABLE play_history (
  id                TEXT PRIMARY KEY,
  user_id           TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  item_id           TEXT NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  version_id        TEXT,
  device_id         TEXT REFERENCES devices (id) ON DELETE SET NULL,
  started_at        INTEGER NOT NULL,
  stopped_at        INTEGER,
  start_position_ms INTEGER NOT NULL DEFAULT 0,
  end_position_ms   INTEGER,
  method            TEXT NOT NULL CHECK (method IN ('direct', 'remux', 'transcode')),
  transcode_reasons TEXT NOT NULL DEFAULT '[]',
  backend           TEXT NOT NULL DEFAULT '',
  client            TEXT NOT NULL DEFAULT '',
  ip                TEXT NOT NULL DEFAULT ''
);
CREATE INDEX play_history_user ON play_history (user_id, started_at);
CREATE INDEX play_history_started ON play_history (started_at);

-- +goose Down
DROP TABLE play_history;
DROP TABLE trickplay;
DROP TABLE markers;
