-- Outgoing notifications: the channels an admin sets up (e-mail, ntfy,
-- Gotify, Discord, a signed webhook) and what each person chose to receive.
-- The channel's secret (SMTP password, token, webhook URL or signing key) is
-- encrypted with the server's key and never leaves the server.

-- +goose Up
CREATE TABLE notify_channels (
  id          TEXT PRIMARY KEY,
  kind        TEXT NOT NULL CHECK (kind IN ('smtp', 'ntfy', 'gotify', 'discord', 'webhook')),
  name        TEXT NOT NULL,
  enabled     INTEGER NOT NULL DEFAULT 1,
  config      TEXT NOT NULL DEFAULT '{}',   -- JSON: address and options, no secrets
  secret_enc  TEXT NOT NULL DEFAULT '',     -- encrypted
  allow_local INTEGER NOT NULL DEFAULT 0,   -- the address may be on the local network
  events      TEXT NOT NULL DEFAULT '[]',   -- JSON array of the events it may carry
  last_status TEXT NOT NULL DEFAULT '',     -- "ok" or the last error (no secrets)
  last_at     INTEGER,
  created_at  INTEGER NOT NULL,
  updated_at  INTEGER NOT NULL
);

CREATE TABLE notify_prefs (
  user_id    TEXT PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  email      TEXT NOT NULL DEFAULT '',
  ntfy_topic TEXT NOT NULL DEFAULT '',
  routes     TEXT NOT NULL DEFAULT '{}',    -- JSON: event -> channel ids
  email_verified  INTEGER NOT NULL DEFAULT 0,  -- the address was confirmed with a code
  verify_hash     TEXT NOT NULL DEFAULT '',    -- hash of the code sent (never the code)
  verify_expires  INTEGER NOT NULL DEFAULT 0,
  verify_attempts INTEGER NOT NULL DEFAULT 0,  -- wrong guesses on this code
  verify_sent     TEXT NOT NULL DEFAULT '[]',  -- JSON: when codes were sent (ms), for the daily limit
  updated_at INTEGER NOT NULL
);

-- +goose Down
DROP TABLE notify_prefs;
DROP TABLE notify_channels;
