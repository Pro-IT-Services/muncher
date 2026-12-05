-- Imports of watch state from Plex, Jellyfin and Emby. Equivalent to the
-- SQLite file, which explains the tables. The report and settings are text,
-- not jsonb: nothing queries inside them, and a backup restores them byte for
-- byte.

-- +goose Up
CREATE TABLE import_runs (
  id          uuid PRIMARY KEY,
  source_kind text NOT NULL CHECK (source_kind IN ('jellyfin', 'emby', 'plex')),
  source_key  text NOT NULL DEFAULT '',
  label       text NOT NULL DEFAULT '',
  settings    text NOT NULL DEFAULT '{}',
  state       text NOT NULL CHECK (state IN ('previewing', 'previewed', 'applying', 'applied', 'failed')),
  report      text NOT NULL DEFAULT '',
  error       text NOT NULL DEFAULT '',
  job_id      text NOT NULL DEFAULT '',
  created_by  uuid REFERENCES users (id) ON DELETE SET NULL,
  created_at  bigint NOT NULL,
  updated_at  bigint NOT NULL,
  finished_at bigint
);
CREATE INDEX import_runs_created ON import_runs (created_at);

CREATE TABLE import_links (
  source_key      text NOT NULL,
  source_playlist text NOT NULL,
  user_id         uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  playlist_id     uuid NOT NULL REFERENCES playlists (id) ON DELETE CASCADE,
  updated_at      bigint NOT NULL,
  PRIMARY KEY (source_key, source_playlist, user_id)
);
CREATE INDEX import_links_playlist ON import_links (playlist_id);

-- +goose Down
DROP TABLE import_links;
DROP TABLE import_runs;
