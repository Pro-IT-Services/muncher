-- Metadata: descriptive item fields, external ids, people, tags, images,
-- collections, and full-text search.

-- +goose Up
ALTER TABLE items ADD COLUMN tagline TEXT NOT NULL DEFAULT '';
ALTER TABLE items ADD COLUMN content_rating TEXT NOT NULL DEFAULT '';
ALTER TABLE items ADD COLUMN community_rating REAL;
ALTER TABLE items ADD COLUMN status TEXT NOT NULL DEFAULT '';
ALTER TABLE items ADD COLUMN original_language TEXT NOT NULL DEFAULT '';
ALTER TABLE items ADD COLUMN metadata_refreshed_at INTEGER;
-- Lower-case, accent-free title text maintained by the server for search.
ALTER TABLE items ADD COLUMN search_text TEXT NOT NULL DEFAULT '';

CREATE TABLE item_external_ids (
  item_id     TEXT NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  provider    TEXT NOT NULL,
  external_id TEXT NOT NULL,
  PRIMARY KEY (item_id, provider)
);
CREATE INDEX item_external_ids_lookup ON item_external_ids (provider, external_id);

CREATE TABLE people (
  id         TEXT PRIMARY KEY,
  name       TEXT NOT NULL,
  name_norm  TEXT NOT NULL,
  tmdb_id    TEXT,
  imdb_id    TEXT NOT NULL DEFAULT '',
  birthday   TEXT NOT NULL DEFAULT '',
  biography  TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX people_tmdb ON people (tmdb_id) WHERE tmdb_id IS NOT NULL;
CREATE INDEX people_name ON people (name_norm);

CREATE TABLE item_people (
  item_id    TEXT NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  person_id  TEXT NOT NULL REFERENCES people (id) ON DELETE CASCADE,
  role       TEXT NOT NULL CHECK (role IN ('actor', 'director', 'writer', 'producer', 'creator', 'composer', 'guest')),
  character  TEXT NOT NULL DEFAULT '',
  sort_order INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (item_id, person_id, role)
);
CREATE INDEX item_people_person ON item_people (person_id);

CREATE TABLE tags (
  id        TEXT PRIMARY KEY,
  kind      TEXT NOT NULL CHECK (kind IN ('genre', 'studio', 'network', 'country', 'keyword')),
  name      TEXT NOT NULL,
  name_norm TEXT NOT NULL,
  UNIQUE (kind, name_norm)
);

CREATE TABLE item_tags (
  item_id TEXT NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  tag_id  TEXT NOT NULL REFERENCES tags (id) ON DELETE CASCADE,
  PRIMARY KEY (item_id, tag_id)
);
CREATE INDEX item_tags_tag ON item_tags (tag_id);

CREATE TABLE collections (
  id          TEXT PRIMARY KEY,
  library_id  TEXT NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
  title       TEXT NOT NULL,
  sort_title  TEXT NOT NULL,
  overview    TEXT NOT NULL DEFAULT '',
  tmdb_id     TEXT NOT NULL DEFAULT '',
  created_at  INTEGER NOT NULL,
  updated_at  INTEGER NOT NULL,
  UNIQUE (library_id, tmdb_id)
);

CREATE TABLE collection_items (
  collection_id TEXT NOT NULL REFERENCES collections (id) ON DELETE CASCADE,
  item_id       TEXT NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  PRIMARY KEY (collection_id, item_id)
);
CREATE INDEX collection_items_item ON collection_items (item_id);

-- Exactly one owner per image. Remote images are fetched into the cache on
-- first use; local images point at files next to the media.
CREATE TABLE images (
  id            TEXT PRIMARY KEY,
  item_id       TEXT REFERENCES items (id) ON DELETE CASCADE,
  person_id     TEXT REFERENCES people (id) ON DELETE CASCADE,
  collection_id TEXT REFERENCES collections (id) ON DELETE CASCADE,
  kind          TEXT NOT NULL CHECK (kind IN ('poster', 'backdrop', 'logo', 'thumb', 'banner', 'still', 'profile')),
  source        TEXT NOT NULL CHECK (source IN ('remote', 'local')),
  url           TEXT NOT NULL DEFAULT '',
  path          TEXT NOT NULL DEFAULT '',
  provider      TEXT NOT NULL DEFAULT '',
  language      TEXT NOT NULL DEFAULT '',
  width         INTEGER,
  height        INTEGER,
  is_selected   INTEGER NOT NULL DEFAULT 0 CHECK (is_selected IN (0, 1)),
  sort_order    INTEGER NOT NULL DEFAULT 0,
  created_at    INTEGER NOT NULL,
  CHECK ((item_id IS NOT NULL) + (person_id IS NOT NULL) + (collection_id IS NOT NULL) = 1)
);
CREATE INDEX images_item ON images (item_id, kind, is_selected);
CREATE INDEX images_person ON images (person_id);
CREATE INDEX images_collection ON images (collection_id);

-- Full-text search over items.search_text, kept in step by triggers.
CREATE VIRTUAL TABLE items_fts USING fts5(item_id UNINDEXED, search_text);

-- +goose StatementBegin
CREATE TRIGGER items_fts_insert AFTER INSERT ON items BEGIN
  INSERT INTO items_fts (item_id, search_text) VALUES (new.id, new.search_text);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER items_fts_delete AFTER DELETE ON items BEGIN
  DELETE FROM items_fts WHERE item_id = old.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER items_fts_update AFTER UPDATE OF search_text ON items BEGIN
  DELETE FROM items_fts WHERE item_id = old.id;
  INSERT INTO items_fts (item_id, search_text) VALUES (new.id, new.search_text);
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER items_fts_update;
DROP TRIGGER items_fts_delete;
DROP TRIGGER items_fts_insert;
DROP TABLE items_fts;
DROP TABLE images;
DROP TABLE collection_items;
DROP TABLE collections;
DROP TABLE item_tags;
DROP TABLE tags;
DROP TABLE item_people;
DROP TABLE people;
DROP TABLE item_external_ids;
ALTER TABLE items DROP COLUMN search_text;
ALTER TABLE items DROP COLUMN metadata_refreshed_at;
ALTER TABLE items DROP COLUMN original_language;
ALTER TABLE items DROP COLUMN status;
ALTER TABLE items DROP COLUMN community_rating;
ALTER TABLE items DROP COLUMN content_rating;
ALTER TABLE items DROP COLUMN tagline;
