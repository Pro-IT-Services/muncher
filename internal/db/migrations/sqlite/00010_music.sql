-- Music: music libraries hold artists, their albums and the albums' tracks,
-- and people keep playlists. SQLite cannot change a CHECK constraint, so
-- libraries and items are rebuilt (https://sqlite.org/lang_altertable.html,
-- "making other kinds of table schema changes"): outside a transaction,
-- with foreign keys off, so dropping the old tables deletes nothing else.
-- Equivalent to the PostgreSQL file.
--
-- An artist is top-level; an album's parent is its artist; a track's parent
-- is its album. show_id points at the artist for albums and tracks, as it
-- points at the show for seasons and episodes. A track's index_number is its
-- track number and parent_index_number its disc.

-- +goose NO TRANSACTION
-- +goose Up
PRAGMA foreign_keys = OFF;

-- +goose StatementBegin
BEGIN;

CREATE TABLE libraries_new (
  id           TEXT PRIMARY KEY,
  name         TEXT NOT NULL,
  kind         TEXT NOT NULL CHECK (kind IN ('movie', 'show', 'music')),
  write_mode   TEXT NOT NULL DEFAULT 'readonly' CHECK (write_mode IN ('readonly', 'managed')),
  settings     TEXT NOT NULL DEFAULT '{}',
  sort_order   INTEGER NOT NULL DEFAULT 0,
  created_at   INTEGER NOT NULL,
  updated_at   INTEGER NOT NULL,
  last_scan_at INTEGER
);
INSERT INTO libraries_new SELECT id, name, kind, write_mode, settings, sort_order, created_at, updated_at, last_scan_at FROM libraries;
DROP TABLE libraries;
ALTER TABLE libraries_new RENAME TO libraries;

CREATE TABLE items_new (
  id                    TEXT PRIMARY KEY,
  library_id            TEXT NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
  kind                  TEXT NOT NULL CHECK (kind IN ('movie', 'show', 'season', 'episode', 'artist', 'album', 'track')),
  parent_id             TEXT REFERENCES items (id) ON DELETE CASCADE,
  show_id               TEXT REFERENCES items (id) ON DELETE CASCADE,
  group_key             TEXT NOT NULL,
  title                 TEXT NOT NULL,
  sort_title            TEXT NOT NULL,
  original_title        TEXT NOT NULL DEFAULT '',
  index_number          INTEGER,
  index_number_end      INTEGER,
  parent_index_number   INTEGER,
  year                  INTEGER,
  premiere_date         TEXT NOT NULL DEFAULT '',
  runtime_ms            INTEGER,
  overview              TEXT NOT NULL DEFAULT '',
  extra                 TEXT NOT NULL DEFAULT '{}',
  locked_fields         TEXT NOT NULL DEFAULT '[]',
  match_state           TEXT NOT NULL DEFAULT 'unmatched' CHECK (match_state IN ('unmatched', 'matched', 'manual')),
  available             INTEGER NOT NULL DEFAULT 0 CHECK (available IN (0, 1)),
  added_at              INTEGER NOT NULL,
  updated_at            INTEGER NOT NULL,
  tagline               TEXT NOT NULL DEFAULT '',
  content_rating        TEXT NOT NULL DEFAULT '',
  community_rating      REAL,
  status                TEXT NOT NULL DEFAULT '',
  original_language     TEXT NOT NULL DEFAULT '',
  metadata_refreshed_at INTEGER,
  search_text           TEXT NOT NULL DEFAULT '',
  content_age           INTEGER,
  UNIQUE (library_id, group_key)
);
INSERT INTO items_new SELECT id, library_id, kind, parent_id, show_id, group_key, title, sort_title, original_title,
  index_number, index_number_end, parent_index_number, year, premiere_date, runtime_ms, overview, extra, locked_fields,
  match_state, available, added_at, updated_at, tagline, content_rating, community_rating, status, original_language,
  metadata_refreshed_at, search_text, content_age FROM items;
DROP TABLE items;
ALTER TABLE items_new RENAME TO items;
CREATE INDEX items_parent ON items (parent_id);
CREATE INDEX items_show ON items (show_id);
CREATE INDEX items_browse ON items (library_id, kind, sort_title);
CREATE INDEX items_added ON items (library_id, kind, added_at);
CREATE TRIGGER items_fts_insert AFTER INSERT ON items BEGIN
  INSERT INTO items_fts (item_id, search_text) VALUES (new.id, new.search_text);
END;
CREATE TRIGGER items_fts_delete AFTER DELETE ON items BEGIN
  DELETE FROM items_fts WHERE item_id = old.id;
END;
CREATE TRIGGER items_fts_update AFTER UPDATE OF search_text ON items BEGIN
  DELETE FROM items_fts WHERE item_id = old.id;
  INSERT INTO items_fts (item_id, search_text) VALUES (new.id, new.search_text);
END;

-- A playlist belongs to one person; its entries keep their order and may
-- repeat a track.
CREATE TABLE playlists (
  id         TEXT PRIMARY KEY,
  user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  name       TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE INDEX playlists_user ON playlists (user_id, name);

CREATE TABLE playlist_entries (
  id          TEXT PRIMARY KEY,
  playlist_id TEXT NOT NULL REFERENCES playlists (id) ON DELETE CASCADE,
  item_id     TEXT NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  position    INTEGER NOT NULL,
  added_at    INTEGER NOT NULL
);
CREATE INDEX playlist_entries_order ON playlist_entries (playlist_id, position);
CREATE INDEX playlist_entries_item ON playlist_entries (item_id);

COMMIT;
-- +goose StatementEnd

PRAGMA foreign_keys = ON;

-- +goose Down
DELETE FROM libraries WHERE kind = 'music';
PRAGMA foreign_keys = OFF;

-- +goose StatementBegin
BEGIN;
DROP TABLE playlist_entries;
DROP TABLE playlists;

CREATE TABLE libraries_new (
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
INSERT INTO libraries_new SELECT id, name, kind, write_mode, settings, sort_order, created_at, updated_at, last_scan_at FROM libraries;
DROP TABLE libraries;
ALTER TABLE libraries_new RENAME TO libraries;

CREATE TABLE items_new (
  id                    TEXT PRIMARY KEY,
  library_id            TEXT NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
  kind                  TEXT NOT NULL CHECK (kind IN ('movie', 'show', 'season', 'episode')),
  parent_id             TEXT REFERENCES items (id) ON DELETE CASCADE,
  show_id               TEXT REFERENCES items (id) ON DELETE CASCADE,
  group_key             TEXT NOT NULL,
  title                 TEXT NOT NULL,
  sort_title            TEXT NOT NULL,
  original_title        TEXT NOT NULL DEFAULT '',
  index_number          INTEGER,
  index_number_end      INTEGER,
  parent_index_number   INTEGER,
  year                  INTEGER,
  premiere_date         TEXT NOT NULL DEFAULT '',
  runtime_ms            INTEGER,
  overview              TEXT NOT NULL DEFAULT '',
  extra                 TEXT NOT NULL DEFAULT '{}',
  locked_fields         TEXT NOT NULL DEFAULT '[]',
  match_state           TEXT NOT NULL DEFAULT 'unmatched' CHECK (match_state IN ('unmatched', 'matched', 'manual')),
  available             INTEGER NOT NULL DEFAULT 0 CHECK (available IN (0, 1)),
  added_at              INTEGER NOT NULL,
  updated_at            INTEGER NOT NULL,
  tagline               TEXT NOT NULL DEFAULT '',
  content_rating        TEXT NOT NULL DEFAULT '',
  community_rating      REAL,
  status                TEXT NOT NULL DEFAULT '',
  original_language     TEXT NOT NULL DEFAULT '',
  metadata_refreshed_at INTEGER,
  search_text           TEXT NOT NULL DEFAULT '',
  content_age           INTEGER,
  UNIQUE (library_id, group_key)
);
INSERT INTO items_new SELECT * FROM items;
DROP TABLE items;
ALTER TABLE items_new RENAME TO items;
CREATE INDEX items_parent ON items (parent_id);
CREATE INDEX items_show ON items (show_id);
CREATE INDEX items_browse ON items (library_id, kind, sort_title);
CREATE INDEX items_added ON items (library_id, kind, added_at);
CREATE TRIGGER items_fts_insert AFTER INSERT ON items BEGIN
  INSERT INTO items_fts (item_id, search_text) VALUES (new.id, new.search_text);
END;
CREATE TRIGGER items_fts_delete AFTER DELETE ON items BEGIN
  DELETE FROM items_fts WHERE item_id = old.id;
END;
CREATE TRIGGER items_fts_update AFTER UPDATE OF search_text ON items BEGIN
  DELETE FROM items_fts WHERE item_id = old.id;
  INSERT INTO items_fts (item_id, search_text) VALUES (new.id, new.search_text);
END;
COMMIT;
-- +goose StatementEnd

PRAGMA foreign_keys = ON;
