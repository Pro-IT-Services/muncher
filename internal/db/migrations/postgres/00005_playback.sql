-- Playback: intro and credits markers, seek preview thumbnails, and play
-- history with how each stream was delivered. Equivalent to the SQLite file.

-- +goose Up
CREATE TABLE markers (
  id         uuid PRIMARY KEY,
  version_id uuid NOT NULL REFERENCES media_versions (id) ON DELETE CASCADE,
  kind       text NOT NULL CHECK (kind IN ('intro', 'credits', 'recap', 'preview')),
  start_ms   bigint NOT NULL,
  end_ms     bigint NOT NULL,
  source     text NOT NULL CHECK (source IN ('chapter', 'detected', 'manual')),
  created_at bigint NOT NULL,
  UNIQUE (version_id, kind)
);

CREATE TABLE trickplay (
  version_id  uuid NOT NULL REFERENCES media_versions (id) ON DELETE CASCADE,
  width       integer NOT NULL,
  height      integer NOT NULL,
  interval_ms bigint NOT NULL,
  tile_cols   integer NOT NULL,
  tile_rows   integer NOT NULL,
  thumb_count integer NOT NULL,
  file_id     uuid NOT NULL REFERENCES media_files (id) ON DELETE CASCADE,
  created_at  bigint NOT NULL,
  PRIMARY KEY (version_id, width)
);

CREATE TABLE play_history (
  id                uuid PRIMARY KEY,
  user_id           uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  item_id           uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  version_id        uuid,
  device_id         uuid REFERENCES devices (id) ON DELETE SET NULL,
  started_at        bigint NOT NULL,
  stopped_at        bigint,
  start_position_ms bigint NOT NULL DEFAULT 0,
  end_position_ms   bigint,
  method            text NOT NULL CHECK (method IN ('direct', 'remux', 'transcode')),
  transcode_reasons jsonb NOT NULL DEFAULT '[]',
  backend           text NOT NULL DEFAULT '',
  client            text NOT NULL DEFAULT '',
  ip                text NOT NULL DEFAULT ''
);
CREATE INDEX play_history_user ON play_history (user_id, started_at);
CREATE INDEX play_history_started ON play_history (started_at);

-- +goose Down
DROP TABLE play_history;
DROP TABLE trickplay;
DROP TABLE markers;
