-- Books for e-readers: app passwords, KOReader's document ids and KOReader's
-- reading places.
--
-- app_passwords are per-person passwords for e-readers and apps that only
-- speak HTTP Basic (OPDS) or KOReader's sync protocol. They open the OPDS
-- catalogue and KOSync, nothing else. Only hashes are kept: the SHA-256 of
-- the password (OPDS), and the SHA-256 of its MD5 (KOSync, whose clients send
-- the MD5 of the password as their key). Both come from 120 random bits, so a
-- fast hash is enough, as for auth_tokens.
--
-- book_digests holds KOReader's partial MD5 of each book file (its document
-- id), with the size and modification time it was worked out from.
--
-- kosync_progress is where KOReader says a person is in a document, as it
-- sent it, and the web reader's place written from it (locator).

-- +goose Up
CREATE TABLE app_passwords (
  id            TEXT PRIMARY KEY,
  user_id       TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  name          TEXT NOT NULL,
  scope         TEXT NOT NULL DEFAULT 'books' CHECK (scope IN ('books')),
  password_hash TEXT NOT NULL UNIQUE,
  kosync_hash   TEXT NOT NULL UNIQUE,
  created_at    INTEGER NOT NULL,
  last_used_at  INTEGER,
  last_ip       TEXT NOT NULL DEFAULT ''
);
CREATE INDEX app_passwords_user ON app_passwords (user_id);

CREATE TABLE book_digests (
  file_id TEXT PRIMARY KEY REFERENCES media_files (id) ON DELETE CASCADE,
  digest  TEXT NOT NULL,
  size    INTEGER NOT NULL,
  mtime   INTEGER NOT NULL
);
CREATE INDEX book_digests_digest ON book_digests (digest);

CREATE TABLE kosync_progress (
  user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  document   TEXT NOT NULL,
  progress   TEXT NOT NULL,
  percentage REAL NOT NULL,
  device     TEXT NOT NULL DEFAULT '',
  device_id  TEXT NOT NULL DEFAULT '',
  locator    TEXT NOT NULL DEFAULT '',
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, document)
);

-- +goose Down
DROP TABLE kosync_progress;
DROP TABLE book_digests;
DROP TABLE app_passwords;
