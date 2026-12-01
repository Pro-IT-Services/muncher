-- Household: per-user library access, age limits, notifications.

-- +goose Up
-- Existing users keep seeing every library.
ALTER TABLE users ADD COLUMN all_libraries INTEGER NOT NULL DEFAULT 1 CHECK (all_libraries IN (0, 1));
-- The oldest minimum age a user may watch; NULL is no limit. max_content_rating
-- keeps the label the admin picked, for display.
ALTER TABLE users ADD COLUMN max_age INTEGER;
ALTER TABLE users ADD COLUMN block_unrated INTEGER NOT NULL DEFAULT 0 CHECK (block_unrated IN (0, 1));

CREATE TABLE user_libraries (
  user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  library_id TEXT NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
  PRIMARY KEY (user_id, library_id)
);

-- Minimum age from content_rating, kept by the server; NULL when unrated.
ALTER TABLE items ADD COLUMN content_age INTEGER;

CREATE TABLE notifications (
  id         TEXT PRIMARY KEY,
  user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  kind       TEXT NOT NULL,
  title      TEXT NOT NULL,
  body       TEXT NOT NULL DEFAULT '',
  link       TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  read_at    INTEGER
);
CREATE INDEX notifications_user ON notifications (user_id, created_at);

-- +goose Down
DROP TABLE notifications;
ALTER TABLE items DROP COLUMN content_age;
DROP TABLE user_libraries;
ALTER TABLE users DROP COLUMN block_unrated;
ALTER TABLE users DROP COLUMN max_age;
ALTER TABLE users DROP COLUMN all_libraries;
