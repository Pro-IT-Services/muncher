-- Books: book libraries hold books (EPUB, PDF, comics) and audiobooks.
-- The kinds a library or item may have now live in two small tables, so
-- later kinds (photos, live TV) are rows instead of another table rebuild.
-- SQLite cannot drop a CHECK constraint, so libraries and items are rebuilt
-- once more, as in 00010. Equivalent to the PostgreSQL file.
--
-- item_people may credit authors and narrators.
-- user_item_data.locator is where a reader is in a book (JSON, e.g.
-- {"spine":3} for an EPUB chapter or {"page":12} for a comic).

-- +goose NO TRANSACTION
-- +goose Up
PRAGMA foreign_keys = OFF;

-- +goose StatementBegin
BEGIN;

CREATE TABLE library_kinds (kind TEXT PRIMARY KEY);
INSERT INTO library_kinds (kind) VALUES
  ('movie'),
  ('show'),
  ('music'),
  ('book');
CREATE TABLE item_kinds (kind TEXT PRIMARY KEY);
INSERT INTO item_kinds (kind) VALUES
  ('movie'),
  ('show'),
  ('season'),
  ('episode'),
  ('artist'),
  ('album'),
  ('track'),
  ('audiobook'),
  ('book');

CREATE TABLE libraries_new (
  id           TEXT PRIMARY KEY,
  name         TEXT NOT NULL,
  kind         TEXT NOT NULL REFERENCES library_kinds (kind),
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
  kind                  TEXT NOT NULL REFERENCES item_kinds (kind),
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

ALTER TABLE user_item_data ADD COLUMN locator TEXT NOT NULL DEFAULT '';

-- Books credit authors and narrators.
CREATE TABLE item_people_new (
  item_id    TEXT NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  person_id  TEXT NOT NULL REFERENCES people (id) ON DELETE CASCADE,
  role       TEXT NOT NULL CHECK (role IN ('actor', 'director', 'writer', 'producer', 'creator', 'composer', 'guest', 'author', 'narrator')),
  character  TEXT NOT NULL DEFAULT '',
  sort_order INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (item_id, person_id, role)
);
INSERT INTO item_people_new SELECT item_id, person_id, role, character, sort_order FROM item_people;
DROP TABLE item_people;
ALTER TABLE item_people_new RENAME TO item_people;
CREATE INDEX item_people_person ON item_people (person_id);

COMMIT;
-- +goose StatementEnd

PRAGMA foreign_keys = ON;

-- +goose Down
DELETE FROM libraries WHERE kind = 'book';
PRAGMA foreign_keys = OFF;

-- +goose StatementBegin
BEGIN;
ALTER TABLE user_item_data DROP COLUMN locator;
DELETE FROM item_people WHERE role IN ('author', 'narrator');
CREATE TABLE item_people_new (
  item_id    TEXT NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  person_id  TEXT NOT NULL REFERENCES people (id) ON DELETE CASCADE,
  role       TEXT NOT NULL CHECK (role IN ('actor', 'director', 'writer', 'producer', 'creator', 'composer', 'guest')),
  character  TEXT NOT NULL DEFAULT '',
  sort_order INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (item_id, person_id, role)
);
INSERT INTO item_people_new SELECT item_id, person_id, role, character, sort_order FROM item_people;
DROP TABLE item_people;
ALTER TABLE item_people_new RENAME TO item_people;
CREATE INDEX item_people_person ON item_people (person_id);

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

DROP TABLE item_kinds;
DROP TABLE library_kinds;
COMMIT;
-- +goose StatementEnd

PRAGMA foreign_keys = ON;
