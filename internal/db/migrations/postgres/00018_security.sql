-- Two-factor sign-in (TOTP): a user's authenticator secret, encrypted with
-- the server's key, the last time step used (codes cannot be replayed), and
-- the hashes of their unused recovery codes.

-- +goose Up
CREATE TABLE user_totp (
  user_id    uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  secret     text NOT NULL DEFAULT '',
  pending    text NOT NULL DEFAULT '',
  enabled    boolean NOT NULL DEFAULT false,
  last_step  bigint NOT NULL DEFAULT 0,
  recovery   text NOT NULL DEFAULT '[]',
  updated_at bigint NOT NULL
);

-- Ratings whose meaning depends on the country ("C" is for children in
-- Canada, adults only in Mexico) were read as for everyone: work them out
-- again (the start-up backfill fills content_age in for NULLs).
UPDATE items SET content_age = NULL WHERE UPPER(TRIM(content_rating)) IN ('C', 'D', 'X');

-- +goose Down
DROP TABLE user_totp;
