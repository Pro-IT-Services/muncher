-- Libraries, the four-layer media model (item → version → file → stream),
-- chapters and per-user watch state. Must stay equivalent to the SQLite file.
-- items.parent_id and show_id are DEFERRABLE so a restore can insert rows in
-- any order inside its transaction.

-- +goose Up
CREATE TABLE libraries (
  id           uuid PRIMARY KEY,
  name         text NOT NULL,
  kind         text NOT NULL CHECK (kind IN ('movie', 'show')),
  write_mode   text NOT NULL DEFAULT 'readonly' CHECK (write_mode IN ('readonly', 'managed')),
  settings     jsonb NOT NULL DEFAULT '{}',
  sort_order   integer NOT NULL DEFAULT 0,
  created_at   bigint NOT NULL,
  updated_at   bigint NOT NULL,
  last_scan_at bigint
);

CREATE TABLE library_paths (
  id         uuid PRIMARY KEY,
  library_id uuid NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
  path       text NOT NULL,
  UNIQUE (library_id, path)
);

CREATE TABLE items (
  id                  uuid PRIMARY KEY,
  library_id          uuid NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
  kind                text NOT NULL CHECK (kind IN ('movie', 'show', 'season', 'episode')),
  parent_id           uuid REFERENCES items (id) ON DELETE CASCADE DEFERRABLE INITIALLY IMMEDIATE,
  show_id             uuid REFERENCES items (id) ON DELETE CASCADE DEFERRABLE INITIALLY IMMEDIATE,
  group_key           text NOT NULL,
  title               text NOT NULL,
  sort_title          text NOT NULL,
  original_title      text NOT NULL DEFAULT '',
  index_number        integer,
  index_number_end    integer,
  parent_index_number integer,
  year                integer,
  premiere_date       text NOT NULL DEFAULT '',
  runtime_ms          bigint,
  overview            text NOT NULL DEFAULT '',
  extra               jsonb NOT NULL DEFAULT '{}',
  locked_fields       jsonb NOT NULL DEFAULT '[]',
  match_state         text NOT NULL DEFAULT 'unmatched' CHECK (match_state IN ('unmatched', 'matched', 'manual')),
  available           boolean NOT NULL DEFAULT false,
  added_at            bigint NOT NULL,
  updated_at          bigint NOT NULL,
  UNIQUE (library_id, group_key)
);
CREATE INDEX items_parent ON items (parent_id);
CREATE INDEX items_show ON items (show_id);
CREATE INDEX items_browse ON items (library_id, kind, sort_title);
CREATE INDEX items_added ON items (library_id, kind, added_at);

CREATE TABLE media_versions (
  id          uuid PRIMARY KEY,
  item_id     uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  version_key text NOT NULL,
  edition     text NOT NULL DEFAULT '',
  label       text NOT NULL DEFAULT '',
  container   text NOT NULL DEFAULT '',
  duration_ms bigint,
  bitrate     bigint,
  width       integer,
  height      integer,
  video_codec text NOT NULL DEFAULT '',
  audio_codec text NOT NULL DEFAULT '',
  hdr_format  text NOT NULL DEFAULT '',
  created_at  bigint NOT NULL,
  UNIQUE (item_id, version_key)
);

CREATE TABLE media_files (
  id            uuid PRIMARY KEY,
  version_id    uuid NOT NULL REFERENCES media_versions (id) ON DELETE CASCADE,
  library_id    uuid NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
  part_index    integer NOT NULL DEFAULT 1,
  path          text NOT NULL UNIQUE,
  size          bigint NOT NULL,
  mtime         bigint NOT NULL,
  content_hash  text NOT NULL,
  container     text NOT NULL DEFAULT '',
  duration_ms   bigint,
  bitrate       bigint,
  probe         jsonb NOT NULL DEFAULT '{}',
  probe_error   text NOT NULL DEFAULT '',
  probed_at     bigint,
  missing_since bigint,
  created_at    bigint NOT NULL,
  updated_at    bigint NOT NULL
);
CREATE INDEX media_files_version ON media_files (version_id);
CREATE INDEX media_files_library ON media_files (library_id);
CREATE INDEX media_files_hash ON media_files (content_hash, size);

CREATE TABLE media_streams (
  id              uuid PRIMARY KEY,
  file_id         uuid NOT NULL REFERENCES media_files (id) ON DELETE CASCADE,
  stream_index    integer NOT NULL,
  kind            text NOT NULL CHECK (kind IN ('video', 'audio', 'subtitle', 'attachment', 'data')),
  codec           text NOT NULL DEFAULT '',
  profile         text NOT NULL DEFAULT '',
  level           integer,
  language        text NOT NULL DEFAULT '',
  title           text NOT NULL DEFAULT '',
  is_default      boolean NOT NULL DEFAULT false,
  is_forced       boolean NOT NULL DEFAULT false,
  is_external     boolean NOT NULL DEFAULT false,
  external_path   text NOT NULL DEFAULT '',
  width           integer,
  height          integer,
  frame_rate      double precision,
  pix_fmt         text NOT NULL DEFAULT '',
  bit_depth       integer,
  color_transfer  text NOT NULL DEFAULT '',
  color_primaries text NOT NULL DEFAULT '',
  hdr_format      text NOT NULL DEFAULT '',
  dv_profile      integer,
  channels        integer,
  channel_layout  text NOT NULL DEFAULT '',
  sample_rate     integer,
  bitrate         bigint
);
CREATE INDEX media_streams_file ON media_streams (file_id);

CREATE TABLE chapters (
  id       uuid PRIMARY KEY,
  file_id  uuid NOT NULL REFERENCES media_files (id) ON DELETE CASCADE,
  idx      integer NOT NULL,
  start_ms bigint NOT NULL,
  end_ms   bigint NOT NULL,
  title    text NOT NULL DEFAULT ''
);
CREATE INDEX chapters_file ON chapters (file_id);

CREATE TABLE user_item_data (
  user_id        uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  item_id        uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  played         boolean NOT NULL DEFAULT false,
  play_count     integer NOT NULL DEFAULT 0,
  position_ms    bigint NOT NULL DEFAULT 0,
  last_played_at bigint,
  is_favorite    boolean NOT NULL DEFAULT false,
  updated_at     bigint NOT NULL,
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
