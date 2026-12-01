-- Libraries, the four-layer media model (item → version → file → stream),
-- chapters and per-user watch state.

-- +goose Up
CREATE TABLE libraries (
  id           TEXT PRIMARY KEY,
  name         TEXT NOT NULL,
  kind         TEXT NOT NULL CHECK (kind IN ('movie', 'show')),
  write_mode   TEXT NOT NULL DEFAULT 'readonly' CHECK (write_mode IN ('readonly', 'managed')),
  settings     TEXT NOT NULL DEFAULT '{}',
  sort_order   INTEGER NOT NULL DEFAULT 0,
  created_at   INTEGER NOT NULL,
  updated_at   INTEGER NOT NULL,
  last_scan_at INTEGER
);

CREATE TABLE library_paths (
  id         TEXT PRIMARY KEY,
  library_id TEXT NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
  path       TEXT NOT NULL,
  UNIQUE (library_id, path)
);

-- movie and show are top-level; season's parent is a show; episode's parent
-- is a season. show_id points at the show for seasons and episodes.
-- group_key identifies an item across scans (see internal/library/scanner.go).
CREATE TABLE items (
  id                  TEXT PRIMARY KEY,
  library_id          TEXT NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
  kind                TEXT NOT NULL CHECK (kind IN ('movie', 'show', 'season', 'episode')),
  parent_id           TEXT REFERENCES items (id) ON DELETE CASCADE,
  show_id             TEXT REFERENCES items (id) ON DELETE CASCADE,
  group_key           TEXT NOT NULL,
  title               TEXT NOT NULL,
  sort_title          TEXT NOT NULL,
  original_title      TEXT NOT NULL DEFAULT '',
  index_number        INTEGER,
  index_number_end    INTEGER,
  parent_index_number INTEGER,
  year                INTEGER,
  premiere_date       TEXT NOT NULL DEFAULT '',
  runtime_ms          INTEGER,
  overview            TEXT NOT NULL DEFAULT '',
  extra               TEXT NOT NULL DEFAULT '{}',
  locked_fields       TEXT NOT NULL DEFAULT '[]',
  match_state         TEXT NOT NULL DEFAULT 'unmatched' CHECK (match_state IN ('unmatched', 'matched', 'manual')),
  available           INTEGER NOT NULL DEFAULT 0 CHECK (available IN (0, 1)),
  added_at            INTEGER NOT NULL,
  updated_at          INTEGER NOT NULL,
  UNIQUE (library_id, group_key)
);
CREATE INDEX items_parent ON items (parent_id);
CREATE INDEX items_show ON items (show_id);
CREATE INDEX items_browse ON items (library_id, kind, sort_title);
CREATE INDEX items_added ON items (library_id, kind, added_at);

CREATE TABLE media_versions (
  id          TEXT PRIMARY KEY,
  item_id     TEXT NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  version_key TEXT NOT NULL,
  edition     TEXT NOT NULL DEFAULT '',
  label       TEXT NOT NULL DEFAULT '',
  container   TEXT NOT NULL DEFAULT '',
  duration_ms INTEGER,
  bitrate     INTEGER,
  width       INTEGER,
  height      INTEGER,
  video_codec TEXT NOT NULL DEFAULT '',
  audio_codec TEXT NOT NULL DEFAULT '',
  hdr_format  TEXT NOT NULL DEFAULT '',
  created_at  INTEGER NOT NULL,
  UNIQUE (item_id, version_key)
);

CREATE TABLE media_files (
  id            TEXT PRIMARY KEY,
  version_id    TEXT NOT NULL REFERENCES media_versions (id) ON DELETE CASCADE,
  library_id    TEXT NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
  part_index    INTEGER NOT NULL DEFAULT 1,
  path          TEXT NOT NULL UNIQUE,
  size          INTEGER NOT NULL,
  mtime         INTEGER NOT NULL,
  content_hash  TEXT NOT NULL,
  container     TEXT NOT NULL DEFAULT '',
  duration_ms   INTEGER,
  bitrate       INTEGER,
  probe         TEXT NOT NULL DEFAULT '{}',
  probe_error   TEXT NOT NULL DEFAULT '',
  probed_at     INTEGER,
  missing_since INTEGER,
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);
CREATE INDEX media_files_version ON media_files (version_id);
CREATE INDEX media_files_library ON media_files (library_id);
CREATE INDEX media_files_hash ON media_files (content_hash, size);

CREATE TABLE media_streams (
  id              TEXT PRIMARY KEY,
  file_id         TEXT NOT NULL REFERENCES media_files (id) ON DELETE CASCADE,
  stream_index    INTEGER NOT NULL,
  kind            TEXT NOT NULL CHECK (kind IN ('video', 'audio', 'subtitle', 'attachment', 'data')),
  codec           TEXT NOT NULL DEFAULT '',
  profile         TEXT NOT NULL DEFAULT '',
  level           INTEGER,
  language        TEXT NOT NULL DEFAULT '',
  title           TEXT NOT NULL DEFAULT '',
  is_default      INTEGER NOT NULL DEFAULT 0 CHECK (is_default IN (0, 1)),
  is_forced       INTEGER NOT NULL DEFAULT 0 CHECK (is_forced IN (0, 1)),
  is_external     INTEGER NOT NULL DEFAULT 0 CHECK (is_external IN (0, 1)),
  external_path   TEXT NOT NULL DEFAULT '',
  width           INTEGER,
  height          INTEGER,
  frame_rate      REAL,
  pix_fmt         TEXT NOT NULL DEFAULT '',
  bit_depth       INTEGER,
  color_transfer  TEXT NOT NULL DEFAULT '',
  color_primaries TEXT NOT NULL DEFAULT '',
  hdr_format      TEXT NOT NULL DEFAULT '',
  dv_profile      INTEGER,
  channels        INTEGER,
  channel_layout  TEXT NOT NULL DEFAULT '',
  sample_rate     INTEGER,
  bitrate         INTEGER
);
CREATE INDEX media_streams_file ON media_streams (file_id);

CREATE TABLE chapters (
  id       TEXT PRIMARY KEY,
  file_id  TEXT NOT NULL REFERENCES media_files (id) ON DELETE CASCADE,
  idx      INTEGER NOT NULL,
  start_ms INTEGER NOT NULL,
  end_ms   INTEGER NOT NULL,
  title    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX chapters_file ON chapters (file_id);

CREATE TABLE user_item_data (
  user_id        TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  item_id        TEXT NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  played         INTEGER NOT NULL DEFAULT 0 CHECK (played IN (0, 1)),
  play_count     INTEGER NOT NULL DEFAULT 0,
  position_ms    INTEGER NOT NULL DEFAULT 0,
  last_played_at INTEGER,
  is_favorite    INTEGER NOT NULL DEFAULT 0 CHECK (is_favorite IN (0, 1)),
  updated_at     INTEGER NOT NULL,
  PRIMARY KEY (user_id, item_id)
);
CREATE INDEX user_item_data_recent ON user_item_data (user_id, last_played_at);

-- +goose Down
DROP TABLE user_item_data;
DROP TABLE chapters;
DROP TABLE media_streams;
DROP TABLE media_files;
DROP TABLE media_versions;
DROP TABLE items;
DROP TABLE library_paths;
DROP TABLE libraries;
