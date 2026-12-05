-- Invite links: an admin's offer of an account with access chosen in
-- advance. Only a hash of the code is kept (the code is shown once); a use
-- is counted in the same transaction that creates the account.
--
-- user_rights holds what an admin (or the invite an account came from)
-- decided for one person beyond their role: downloads, and two-factor
-- sign-in before anything else.

-- +goose Up
CREATE TABLE invites (
  id            TEXT PRIMARY KEY,
  code_hash     TEXT NOT NULL UNIQUE,
  created_by    TEXT REFERENCES users (id) ON DELETE SET NULL,
  created_at    INTEGER NOT NULL,
  expires_at    INTEGER NOT NULL,
  max_uses      INTEGER NOT NULL CHECK (max_uses > 0),
  uses          INTEGER NOT NULL DEFAULT 0,
  revoked_at    INTEGER,
  note          TEXT NOT NULL DEFAULT '',
  role          TEXT NOT NULL CHECK (role IN ('admin', 'user', 'child')),
  all_libraries INTEGER NOT NULL DEFAULT 1,
  max_age       INTEGER,
  block_unrated INTEGER NOT NULL DEFAULT 0,
  can_download  INTEGER,                    -- NULL: the server's rule for the role
  can_request   INTEGER,                    -- NULL: the server's rule for the role
  require_2fa   INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE invite_libraries (
  invite_id  TEXT NOT NULL REFERENCES invites (id) ON DELETE CASCADE,
  library_id TEXT NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
  PRIMARY KEY (invite_id, library_id)
);

CREATE TABLE invite_uses (
  invite_id TEXT NOT NULL REFERENCES invites (id) ON DELETE CASCADE,
  user_id   TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  used_at   INTEGER NOT NULL,
  PRIMARY KEY (invite_id, user_id)
);
CREATE INDEX invite_uses_user ON invite_uses (user_id);

CREATE TABLE user_rights (
  user_id      TEXT PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  can_download INTEGER,                     -- NULL: the server's rule for the role
  require_2fa  INTEGER NOT NULL DEFAULT 0,
  updated_at   INTEGER NOT NULL
);

-- +goose Down
DROP TABLE user_rights;
DROP TABLE invite_uses;
DROP TABLE invite_libraries;
DROP TABLE invites;
