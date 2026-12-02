-- Downloads: smaller copies of titles made for watching offline. The files
-- live in the cache folder and can always be made again, so this table is
-- not backed up.

-- +goose Up
CREATE TABLE downloads (
  id          TEXT PRIMARY KEY,
  user_id     TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  item_id     TEXT NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  version_id  TEXT REFERENCES media_versions (id) ON DELETE SET NULL,
  quality     TEXT NOT NULL CHECK (quality IN ('1080p', '720p', '480p')),
  state       TEXT NOT NULL CHECK (state IN ('queued', 'converting', 'ready', 'failed', 'expired')),
  progress    REAL NOT NULL DEFAULT 0,
  size        INTEGER,
  error       TEXT NOT NULL DEFAULT '',
  file_name   TEXT NOT NULL,
  created_at  INTEGER NOT NULL,
  finished_at INTEGER,
  expires_at  INTEGER
);
CREATE INDEX downloads_user ON downloads (user_id, created_at);
CREATE INDEX downloads_state ON downloads (state, expires_at);

-- +goose Down
DROP TABLE downloads;
