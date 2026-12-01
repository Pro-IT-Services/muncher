-- Metadata: descriptive item fields, external ids, people, tags, images,
-- collections, and full-text search. Equivalent to the SQLite file; search
-- uses an expression index instead of an FTS table.

-- +goose Up
ALTER TABLE items ADD COLUMN tagline text NOT NULL DEFAULT '';
ALTER TABLE items ADD COLUMN content_rating text NOT NULL DEFAULT '';
ALTER TABLE items ADD COLUMN community_rating double precision;
ALTER TABLE items ADD COLUMN status text NOT NULL DEFAULT '';
ALTER TABLE items ADD COLUMN original_language text NOT NULL DEFAULT '';
ALTER TABLE items ADD COLUMN metadata_refreshed_at bigint;
ALTER TABLE items ADD COLUMN search_text text NOT NULL DEFAULT '';
CREATE INDEX items_search ON items USING gin (to_tsvector('simple', search_text));

CREATE TABLE item_external_ids (
  item_id     uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  provider    text NOT NULL,
  external_id text NOT NULL,
  PRIMARY KEY (item_id, provider)
);
CREATE INDEX item_external_ids_lookup ON item_external_ids (provider, external_id);

CREATE TABLE people (
  id         uuid PRIMARY KEY,
  name       text NOT NULL,
  name_norm  text NOT NULL,
  tmdb_id    text,
  imdb_id    text NOT NULL DEFAULT '',
  birthday   text NOT NULL DEFAULT '',
  biography  text NOT NULL DEFAULT '',
  created_at bigint NOT NULL,
  updated_at bigint NOT NULL
);
CREATE UNIQUE INDEX people_tmdb ON people (tmdb_id) WHERE tmdb_id IS NOT NULL;
CREATE INDEX people_name ON people (name_norm);

CREATE TABLE item_people (
  item_id    uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  person_id  uuid NOT NULL REFERENCES people (id) ON DELETE CASCADE,
  role       text NOT NULL CHECK (role IN ('actor', 'director', 'writer', 'producer', 'creator', 'composer', 'guest')),
  character  text NOT NULL DEFAULT '',
  sort_order integer NOT NULL DEFAULT 0,
  PRIMARY KEY (item_id, person_id, role)
);
CREATE INDEX item_people_person ON item_people (person_id);

CREATE TABLE tags (
  id        uuid PRIMARY KEY,
  kind      text NOT NULL CHECK (kind IN ('genre', 'studio', 'network', 'country', 'keyword')),
  name      text NOT NULL,
  name_norm text NOT NULL,
  UNIQUE (kind, name_norm)
);

CREATE TABLE item_tags (
  item_id uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  tag_id  uuid NOT NULL REFERENCES tags (id) ON DELETE CASCADE,
  PRIMARY KEY (item_id, tag_id)
);
CREATE INDEX item_tags_tag ON item_tags (tag_id);

CREATE TABLE collections (
  id          uuid PRIMARY KEY,
  library_id  uuid NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
  title       text NOT NULL,
  sort_title  text NOT NULL,
  overview    text NOT NULL DEFAULT '',
  tmdb_id     text NOT NULL DEFAULT '',
  created_at  bigint NOT NULL,
  updated_at  bigint NOT NULL,
  UNIQUE (library_id, tmdb_id)
);

CREATE TABLE collection_items (
  collection_id uuid NOT NULL REFERENCES collections (id) ON DELETE CASCADE,
  item_id       uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  PRIMARY KEY (collection_id, item_id)
);
CREATE INDEX collection_items_item ON collection_items (item_id);

CREATE TABLE images (
  id            uuid PRIMARY KEY,
  item_id       uuid REFERENCES items (id) ON DELETE CASCADE,
  person_id     uuid REFERENCES people (id) ON DELETE CASCADE,
  collection_id uuid REFERENCES collections (id) ON DELETE CASCADE,
  kind          text NOT NULL CHECK (kind IN ('poster', 'backdrop', 'logo', 'thumb', 'banner', 'still', 'profile')),
  source        text NOT NULL CHECK (source IN ('remote', 'local')),
  url           text NOT NULL DEFAULT '',
  path          text NOT NULL DEFAULT '',
  provider      text NOT NULL DEFAULT '',
  language      text NOT NULL DEFAULT '',
  width         integer,
  height        integer,
  is_selected   boolean NOT NULL DEFAULT false,
  sort_order    integer NOT NULL DEFAULT 0,
  created_at    bigint NOT NULL,
  CHECK (num_nonnulls(item_id, person_id, collection_id) = 1)
);
CREATE INDEX images_item ON images (item_id, kind, is_selected);
CREATE INDEX images_person ON images (person_id);
CREATE INDEX images_collection ON images (collection_id);

-- +goose Down
DROP TABLE images;
DROP TABLE collection_items;
DROP TABLE collections;
DROP TABLE item_tags;
DROP TABLE tags;
DROP TABLE item_people;
DROP TABLE people;
DROP TABLE item_external_ids;
DROP INDEX items_search;
ALTER TABLE items DROP COLUMN search_text;
ALTER TABLE items DROP COLUMN metadata_refreshed_at;
ALTER TABLE items DROP COLUMN original_language;
ALTER TABLE items DROP COLUMN status;
ALTER TABLE items DROP COLUMN community_rating;
ALTER TABLE items DROP COLUMN content_rating;
ALTER TABLE items DROP COLUMN tagline;
