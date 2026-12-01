-- Phase 0 schema: system settings, users, devices, auth tokens, activity log.
-- Conventions (see docs/PLAN.md section 6.1): UUIDv7 ids as TEXT, Unix milliseconds
-- as INTEGER, booleans as 0/1, JSON as TEXT.

-- +goose Up
CREATE TABLE settings (
  key        TEXT PRIMARY KEY,
  value      TEXT NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE users (
  id                 TEXT PRIMARY KEY,
  username           TEXT NOT NULL,
  username_norm      TEXT NOT NULL UNIQUE,
  display_name       TEXT NOT NULL DEFAULT '',
  password_hash      TEXT NOT NULL,
  role               TEXT NOT NULL CHECK (role IN ('owner', 'admin', 'user', 'child')),
  is_disabled        INTEGER NOT NULL DEFAULT 0 CHECK (is_disabled IN (0, 1)),
  max_content_rating TEXT,
  prefs              TEXT NOT NULL DEFAULT '{}',
  created_at         INTEGER NOT NULL,
  last_login_at      INTEGER
);

CREATE TABLE devices (
  id               TEXT PRIMARY KEY,
  user_id          TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  client_device_id TEXT NOT NULL,
  name             TEXT NOT NULL,
  client           TEXT NOT NULL,
  client_version   TEXT NOT NULL DEFAULT '',
  platform         TEXT NOT NULL DEFAULT '',
  created_at       INTEGER NOT NULL,
  last_seen_at     INTEGER NOT NULL,
  last_ip          TEXT NOT NULL DEFAULT '',
  UNIQUE (user_id, client_device_id)
);

CREATE TABLE auth_tokens (
  id           TEXT PRIMARY KEY,
  user_id      TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  device_id    TEXT REFERENCES devices (id) ON DELETE CASCADE,
  kind         TEXT NOT NULL CHECK (kind IN ('session', 'api_key', 'device_code')),
  name         TEXT NOT NULL DEFAULT '',
  token_hash   TEXT NOT NULL UNIQUE,
  scopes       TEXT NOT NULL DEFAULT '[]',
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER,
  expires_at   INTEGER,
  revoked_at   INTEGER
);
CREATE INDEX auth_tokens_user ON auth_tokens (user_id);
CREATE INDEX auth_tokens_device ON auth_tokens (device_id);

CREATE TABLE activity_log (
  id       TEXT PRIMARY KEY,
  at       INTEGER NOT NULL,
  user_id  TEXT REFERENCES users (id) ON DELETE SET NULL,
  severity TEXT NOT NULL CHECK (severity IN ('debug', 'info', 'warn', 'error')),
  kind     TEXT NOT NULL,
  message  TEXT NOT NULL,
  data     TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX activity_log_at ON activity_log (at);

-- +goose Down
DROP TABLE activity_log;
DROP TABLE auth_tokens;
DROP TABLE devices;
DROP TABLE users;
DROP TABLE settings;
