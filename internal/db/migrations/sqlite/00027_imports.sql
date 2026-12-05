-- Imports of watch state from Plex, Jellyfin and Emby.
--
-- import_runs is one import: where from (the kind of server and a label such
-- as its host or the database file's name), the settings it ran with (the
-- address or file path, path rewrites and which source person goes to which
-- account), its state and its report. The source server's API key is never
-- stored: it lives in the server's memory for one job only.
--
-- source_key names the source server (its own id where it has one), so a
-- later run against the same server finds what an earlier one made.
--
-- import_links remembers which playlist an import made for a person from a
-- source playlist, so running the import again updates that playlist instead
-- of making another.

-- +goose Up
CREATE TABLE import_runs (
  id          TEXT PRIMARY KEY,
  source_kind TEXT NOT NULL CHECK (source_kind IN ('jellyfin', 'emby', 'plex')),
  source_key  TEXT NOT NULL DEFAULT '',
  label       TEXT NOT NULL DEFAULT '',
  settings    TEXT NOT NULL DEFAULT '{}',
  state       TEXT NOT NULL CHECK (state IN ('previewing', 'previewed', 'applying', 'applied', 'failed')),
  report      TEXT NOT NULL DEFAULT '',
  error       TEXT NOT NULL DEFAULT '',
  job_id      TEXT NOT NULL DEFAULT '',
  created_by  TEXT REFERENCES users (id) ON DELETE SET NULL,
  created_at  INTEGER NOT NULL,
  updated_at  INTEGER NOT NULL,
  finished_at INTEGER
);
CREATE INDEX import_runs_created ON import_runs (created_at);

CREATE TABLE import_links (
  source_key      TEXT NOT NULL,
  source_playlist TEXT NOT NULL,
  user_id         TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  playlist_id     TEXT NOT NULL REFERENCES playlists (id) ON DELETE CASCADE,
  updated_at      INTEGER NOT NULL,
  PRIMARY KEY (source_key, source_playlist, user_id)
);
CREATE INDEX import_links_playlist ON import_links (playlist_id);

-- +goose Down
DROP TABLE import_links;
DROP TABLE import_runs;
