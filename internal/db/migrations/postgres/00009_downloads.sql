-- Downloads: smaller copies of titles made for watching offline. The files
-- live in the cache folder and can always be made again, so this table is
-- not backed up. Equivalent to the SQLite file.

-- +goose Up
CREATE TABLE downloads (
  id          uuid PRIMARY KEY,
  user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  item_id     uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  version_id  uuid REFERENCES media_versions (id) ON DELETE SET NULL,
  quality     text NOT NULL CHECK (quality IN ('1080p', '720p', '480p')),
  state       text NOT NULL CHECK (state IN ('queued', 'converting', 'ready', 'failed', 'expired')),
  progress    double precision NOT NULL DEFAULT 0,
  size        bigint,
  error       text NOT NULL DEFAULT '',
  file_name   text NOT NULL,
  created_at  bigint NOT NULL,
  finished_at bigint,
  expires_at  bigint
);
CREATE INDEX downloads_user ON downloads (user_id, created_at);
CREATE INDEX downloads_state ON downloads (state, expires_at);

-- +goose Down
DROP TABLE downloads;
