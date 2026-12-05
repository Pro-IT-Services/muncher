-- Books for e-readers: app passwords, KOReader's document ids and KOReader's
-- reading places. Equivalent to the SQLite file, which explains the tables.

-- +goose Up
CREATE TABLE app_passwords (
  id            uuid PRIMARY KEY,
  user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  name          text NOT NULL,
  scope         text NOT NULL DEFAULT 'books' CHECK (scope IN ('books')),
  password_hash text NOT NULL UNIQUE,
  kosync_hash   text NOT NULL UNIQUE,
  created_at    bigint NOT NULL,
  last_used_at  bigint,
  last_ip       text NOT NULL DEFAULT ''
);
CREATE INDEX app_passwords_user ON app_passwords (user_id);

CREATE TABLE book_digests (
  file_id uuid PRIMARY KEY REFERENCES media_files (id) ON DELETE CASCADE,
  digest  text NOT NULL,
  size    bigint NOT NULL,
  mtime   bigint NOT NULL
);
CREATE INDEX book_digests_digest ON book_digests (digest);

CREATE TABLE kosync_progress (
  user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  document   text NOT NULL,
  progress   text NOT NULL,
  percentage double precision NOT NULL,
  device     text NOT NULL DEFAULT '',
  device_id  text NOT NULL DEFAULT '',
  locator    text NOT NULL DEFAULT '',
  updated_at bigint NOT NULL,
  PRIMARY KEY (user_id, document)
);

-- +goose Down
DROP TABLE kosync_progress;
DROP TABLE book_digests;
DROP TABLE app_passwords;
