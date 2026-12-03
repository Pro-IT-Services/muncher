-- Two-factor sign-in (TOTP): a user's authenticator secret, encrypted with
-- the server's key, the last time step used (codes cannot be replayed), and
-- the hashes of their unused recovery codes.

-- +goose Up
CREATE TABLE user_totp (
  user_id    TEXT PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  secret     TEXT NOT NULL DEFAULT '',    -- the confirmed secret (encrypted)
  pending    TEXT NOT NULL DEFAULT '',    -- a secret being set up (encrypted)
  enabled    INTEGER NOT NULL DEFAULT 0,
  last_step  INTEGER NOT NULL DEFAULT 0,
  recovery   TEXT NOT NULL DEFAULT '[]',  -- JSON array of SHA-256 hashes
  updated_at INTEGER NOT NULL
);

-- Ratings whose meaning depends on the country ("C" is for children in
-- Canada, adults only in Mexico) were read as for everyone: work them out
-- again (the start-up backfill fills content_age in for NULLs).
UPDATE items SET content_age = NULL WHERE UPPER(TRIM(content_rating)) IN ('C', 'D', 'X');

-- +goose Down
DROP TABLE user_totp;
