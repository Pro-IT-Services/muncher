-- Outgoing notifications: the channels an admin sets up (e-mail, ntfy,
-- Gotify, Discord, a signed webhook) and what each person chose to receive.
-- Equivalent to the SQLite file.

-- +goose Up
CREATE TABLE notify_channels (
  id          uuid PRIMARY KEY,
  kind        text NOT NULL CHECK (kind IN ('smtp', 'ntfy', 'gotify', 'discord', 'webhook')),
  name        text NOT NULL,
  enabled     boolean NOT NULL DEFAULT true,
  config      text NOT NULL DEFAULT '{}',
  secret_enc  text NOT NULL DEFAULT '',
  allow_local boolean NOT NULL DEFAULT false,
  events      text NOT NULL DEFAULT '[]',
  last_status text NOT NULL DEFAULT '',
  last_at     bigint,
  created_at  bigint NOT NULL,
  updated_at  bigint NOT NULL
);

CREATE TABLE notify_prefs (
  user_id    uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  email      text NOT NULL DEFAULT '',
  ntfy_topic text NOT NULL DEFAULT '',
  routes     text NOT NULL DEFAULT '{}',
  email_verified  boolean NOT NULL DEFAULT false,
  verify_hash     text NOT NULL DEFAULT '',
  verify_expires  bigint NOT NULL DEFAULT 0,
  verify_attempts integer NOT NULL DEFAULT 0,
  verify_sent     text NOT NULL DEFAULT '[]',
  updated_at bigint NOT NULL
);

-- +goose Down
DROP TABLE notify_prefs;
DROP TABLE notify_channels;
