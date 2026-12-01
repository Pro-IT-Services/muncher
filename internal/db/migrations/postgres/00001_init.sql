-- Phase 0 schema: system settings, users, devices, auth tokens, activity log.
-- Must stay equivalent to migrations/sqlite/00001_init.sql (docs/PLAN.md section 6.1).

-- +goose Up
CREATE TABLE settings (
  key        text PRIMARY KEY,
  value      jsonb NOT NULL,
  updated_at bigint NOT NULL
);

CREATE TABLE users (
  id                 uuid PRIMARY KEY,
  username           text NOT NULL,
  username_norm      text NOT NULL UNIQUE,
  display_name       text NOT NULL DEFAULT '',
  password_hash      text NOT NULL,
  role               text NOT NULL CHECK (role IN ('owner', 'admin', 'user', 'child')),
  is_disabled        boolean NOT NULL DEFAULT false,
  max_content_rating text,
  prefs              jsonb NOT NULL DEFAULT '{}',
  created_at         bigint NOT NULL,
  last_login_at      bigint
);

CREATE TABLE devices (
  id               uuid PRIMARY KEY,
  user_id          uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  client_device_id text NOT NULL,
  name             text NOT NULL,
  client           text NOT NULL,
  client_version   text NOT NULL DEFAULT '',
  platform         text NOT NULL DEFAULT '',
  created_at       bigint NOT NULL,
  last_seen_at     bigint NOT NULL,
  last_ip          text NOT NULL DEFAULT '',
  UNIQUE (user_id, client_device_id)
);

CREATE TABLE auth_tokens (
  id           uuid PRIMARY KEY,
  user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  device_id    uuid REFERENCES devices (id) ON DELETE CASCADE,
  kind         text NOT NULL CHECK (kind IN ('session', 'api_key', 'device_code')),
  name         text NOT NULL DEFAULT '',
  token_hash   text NOT NULL UNIQUE,
  scopes       jsonb NOT NULL DEFAULT '[]',
  created_at   bigint NOT NULL,
  last_used_at bigint,
  expires_at   bigint,
  revoked_at   bigint
);
CREATE INDEX auth_tokens_user ON auth_tokens (user_id);
CREATE INDEX auth_tokens_device ON auth_tokens (device_id);

CREATE TABLE activity_log (
  id       uuid PRIMARY KEY,
  at       bigint NOT NULL,
  user_id  uuid REFERENCES users (id) ON DELETE SET NULL,
  severity text NOT NULL CHECK (severity IN ('debug', 'info', 'warn', 'error')),
  kind     text NOT NULL,
  message  text NOT NULL,
  data     jsonb NOT NULL DEFAULT '{}'
);
CREATE INDEX activity_log_at ON activity_log (at);

-- +goose Down
DROP TABLE activity_log;
DROP TABLE auth_tokens;
DROP TABLE devices;
DROP TABLE users;
DROP TABLE settings;
