-- Home and watching: titles a person hid from Continue Watching (their
-- progress stays), thumbs up and down, and the watchlist. A watchlist entry
-- is a library title, a TMDb title not in the library yet (item_id empty;
-- linked when it arrives), or both once it has arrived.

-- +goose Up
CREATE TABLE user_hidden_watching (
  user_id   TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  item_id   TEXT NOT NULL REFERENCES items (id) ON DELETE CASCADE, -- a movie or show
  hidden_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, item_id)
);

-- rating: -1 (thumbs down) or 1 (thumbs up); no row means none. Stars can
-- widen the range later.
CREATE TABLE user_ratings (
  user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  item_id    TEXT NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  rating     INTEGER NOT NULL CHECK (rating IN (-1, 1)),
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, item_id)
);

CREATE TABLE user_watchlist (
  id         TEXT PRIMARY KEY,
  user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  kind       TEXT NOT NULL CHECK (kind IN ('movie', 'show')),
  item_id    TEXT REFERENCES items (id) ON DELETE CASCADE,
  tmdb_id    INTEGER,
  title      TEXT NOT NULL DEFAULT '',
  year       INTEGER,
  poster_url TEXT NOT NULL DEFAULT '',
  added_at   INTEGER NOT NULL,
  linked_at  INTEGER,
  CHECK (item_id IS NOT NULL OR tmdb_id IS NOT NULL)
);
CREATE UNIQUE INDEX user_watchlist_item ON user_watchlist (user_id, item_id) WHERE item_id IS NOT NULL;
CREATE UNIQUE INDEX user_watchlist_tmdb ON user_watchlist (user_id, kind, tmdb_id) WHERE tmdb_id IS NOT NULL;
CREATE INDEX user_watchlist_waiting ON user_watchlist (kind, tmdb_id) WHERE item_id IS NULL;

-- +goose Down
DROP TABLE user_watchlist;
DROP TABLE user_ratings;
DROP TABLE user_hidden_watching;
