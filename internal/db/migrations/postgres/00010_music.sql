-- Music: music libraries hold artists, their albums and the albums' tracks,
-- and people keep playlists. Equivalent to the SQLite file.

-- +goose Up
ALTER TABLE libraries DROP CONSTRAINT libraries_kind_check;
ALTER TABLE libraries ADD CONSTRAINT libraries_kind_check CHECK (kind IN ('movie', 'show', 'music'));
ALTER TABLE items DROP CONSTRAINT items_kind_check;
ALTER TABLE items ADD CONSTRAINT items_kind_check
  CHECK (kind IN ('movie', 'show', 'season', 'episode', 'artist', 'album', 'track'));

CREATE TABLE playlists (
  id         uuid PRIMARY KEY,
  user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  name       text NOT NULL,
  created_at bigint NOT NULL,
  updated_at bigint NOT NULL
);
CREATE INDEX playlists_user ON playlists (user_id, name);

CREATE TABLE playlist_entries (
  id          uuid PRIMARY KEY,
  playlist_id uuid NOT NULL REFERENCES playlists (id) ON DELETE CASCADE,
  item_id     uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  position    integer NOT NULL,
  added_at    bigint NOT NULL
);
CREATE INDEX playlist_entries_order ON playlist_entries (playlist_id, position);
CREATE INDEX playlist_entries_item ON playlist_entries (item_id);

-- +goose Down
DROP TABLE playlist_entries;
DROP TABLE playlists;
DELETE FROM libraries WHERE kind = 'music';
ALTER TABLE items DROP CONSTRAINT items_kind_check;
ALTER TABLE items ADD CONSTRAINT items_kind_check CHECK (kind IN ('movie', 'show', 'season', 'episode'));
ALTER TABLE libraries DROP CONSTRAINT libraries_kind_check;
ALTER TABLE libraries ADD CONSTRAINT libraries_kind_check CHECK (kind IN ('movie', 'show'));
