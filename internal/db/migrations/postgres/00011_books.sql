-- Books: book libraries hold books (EPUB, PDF, comics) and audiobooks.
-- The kinds a library or item may have now live in two small tables, so
-- later kinds are rows instead of new constraints. Equivalent to the
-- SQLite file.

-- +goose Up
CREATE TABLE library_kinds (kind text PRIMARY KEY);
INSERT INTO library_kinds (kind) VALUES
  ('movie'),
  ('show'),
  ('music'),
  ('book');
CREATE TABLE item_kinds (kind text PRIMARY KEY);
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

ALTER TABLE libraries DROP CONSTRAINT libraries_kind_check;
ALTER TABLE libraries ADD CONSTRAINT libraries_kind_fkey FOREIGN KEY (kind) REFERENCES library_kinds (kind);
ALTER TABLE items DROP CONSTRAINT items_kind_check;
ALTER TABLE items ADD CONSTRAINT items_kind_fkey FOREIGN KEY (kind) REFERENCES item_kinds (kind);

ALTER TABLE user_item_data ADD COLUMN locator text NOT NULL DEFAULT '';

-- Books credit authors and narrators.
ALTER TABLE item_people DROP CONSTRAINT item_people_role_check;
ALTER TABLE item_people ADD CONSTRAINT item_people_role_check
  CHECK (role IN ('actor', 'director', 'writer', 'producer', 'creator', 'composer', 'guest', 'author', 'narrator'));

-- +goose Down
DELETE FROM item_people WHERE role IN ('author', 'narrator');
ALTER TABLE item_people DROP CONSTRAINT item_people_role_check;
ALTER TABLE item_people ADD CONSTRAINT item_people_role_check CHECK (role IN ('actor', 'director', 'writer', 'producer', 'creator', 'composer', 'guest'));
ALTER TABLE user_item_data DROP COLUMN locator;
DELETE FROM libraries WHERE kind = 'book';
DELETE FROM items WHERE kind IN ('audiobook', 'book');
ALTER TABLE items DROP CONSTRAINT items_kind_fkey;
ALTER TABLE items ADD CONSTRAINT items_kind_check
  CHECK (kind IN ('movie', 'show', 'season', 'episode', 'artist', 'album', 'track'));
ALTER TABLE libraries DROP CONSTRAINT libraries_kind_fkey;
ALTER TABLE libraries ADD CONSTRAINT libraries_kind_check CHECK (kind IN ('movie', 'show', 'music'));
DROP TABLE item_kinds;
DROP TABLE library_kinds;
