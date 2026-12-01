-- Household: per-user library access, age limits, notifications.
-- Equivalent to the SQLite file.

-- +goose Up
ALTER TABLE users ADD COLUMN all_libraries boolean NOT NULL DEFAULT TRUE;
ALTER TABLE users ADD COLUMN max_age integer;
ALTER TABLE users ADD COLUMN block_unrated boolean NOT NULL DEFAULT FALSE;

CREATE TABLE user_libraries (
  user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  library_id uuid NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
  PRIMARY KEY (user_id, library_id)
);

ALTER TABLE items ADD COLUMN content_age integer;

CREATE TABLE notifications (
  id         uuid PRIMARY KEY,
  user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  kind       text NOT NULL,
  title      text NOT NULL,
  body       text NOT NULL DEFAULT '',
  link       text NOT NULL DEFAULT '',
  created_at bigint NOT NULL,
  read_at    bigint
);
CREATE INDEX notifications_user ON notifications (user_id, created_at);

-- +goose Down
DROP TABLE notifications;
ALTER TABLE items DROP COLUMN content_age;
DROP TABLE user_libraries;
ALTER TABLE users DROP COLUMN block_unrated;
ALTER TABLE users DROP COLUMN max_age;
ALTER TABLE users DROP COLUMN all_libraries;
