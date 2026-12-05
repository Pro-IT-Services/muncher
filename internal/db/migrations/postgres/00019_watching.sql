-- Home and watching: titles a person hid from Continue Watching (their
-- progress stays), thumbs up and down, and the watchlist. A watchlist entry
-- is a library title, a TMDb title not in the library yet (item_id empty;
-- linked when it arrives), or both once it has arrived. Equivalent to the
-- SQLite file.

-- +goose Up
CREATE TABLE user_hidden_watching (
  user_id   uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  item_id   uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE, -- a movie or show
  hidden_at bigint NOT NULL,
  PRIMARY KEY (user_id, item_id)
);

-- rating: -1 (thumbs down) or 1 (thumbs up); no row means none. Stars can
-- widen the range later.
CREATE TABLE user_ratings (
  user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  item_id    uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  rating     smallint NOT NULL CHECK (rating IN (-1, 1)),
  updated_at bigint NOT NULL,
  PRIMARY KEY (user_id, item_id)
);

CREATE TABLE user_watchlist (
  id         uuid PRIMARY KEY,
  user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  kind       TEXT NOT NULL CHECK (kind IN ('movie', 'show')),
  item_id    uuid REFERENCES items (id) ON DELETE CASCADE,
  tmdb_id    integer,
  title      TEXT NOT NULL DEFAULT '',
  year       integer,
  poster_url TEXT NOT NULL DEFAULT '',
  added_at   bigint NOT NULL,
  linked_at  bigint,
  CHECK (item_id IS NOT NULL OR tmdb_id IS NOT NULL)
);
CREATE UNIQUE INDEX user_watchlist_item ON user_watchlist (user_id, item_id) WHERE item_id IS NOT NULL;
CREATE UNIQUE INDEX user_watchlist_tmdb ON user_watchlist (user_id, kind, tmdb_id) WHERE tmdb_id IS NOT NULL;
CREATE INDEX user_watchlist_waiting ON user_watchlist (kind, tmdb_id) WHERE item_id IS NULL;

-- +goose Down
DROP TABLE user_watchlist;
DROP TABLE user_ratings;
DROP TABLE user_hidden_watching;
