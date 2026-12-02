-- Requests: users ask for movies and shows, admins approve them, and
-- approved requests go to Radarr, Sonarr or a webhook. Issues: users report
-- problems with titles. Ratings from other sites (OMDb).

-- +goose Up
CREATE TABLE fulfil_targets (
  id         TEXT PRIMARY KEY,
  kind       TEXT NOT NULL CHECK (kind IN ('radarr', 'sonarr', 'webhook')),
  name       TEXT NOT NULL,
  base_url   TEXT NOT NULL,
  -- API key (Radarr, Sonarr) or signing secret (webhook), encrypted.
  secret_enc TEXT NOT NULL DEFAULT '',
  is_4k      INTEGER NOT NULL DEFAULT 0,
  is_default INTEGER NOT NULL DEFAULT 0,
  enabled    INTEGER NOT NULL DEFAULT 1,
  -- Quality profile, root folder, tags, search on add …
  options    TEXT NOT NULL DEFAULT '{}',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE requests (
  id             TEXT PRIMARY KEY,
  requested_by   TEXT REFERENCES users (id) ON DELETE SET NULL,
  media_type     TEXT NOT NULL CHECK (media_type IN ('movie', 'show')),
  tmdb_id        INTEGER NOT NULL,
  tvdb_id        INTEGER,
  imdb_id        TEXT NOT NULL DEFAULT '',
  title          TEXT NOT NULL,
  year           INTEGER,
  poster_path    TEXT NOT NULL DEFAULT '', -- TMDb image path, e.g. /abc.jpg
  is_4k          INTEGER NOT NULL DEFAULT 0,
  status         TEXT NOT NULL CHECK (status IN ('pending', 'approved', 'declined', 'processing', 'partial', 'available', 'failed')),
  note           TEXT NOT NULL DEFAULT '',
  decided_by     TEXT REFERENCES users (id) ON DELETE SET NULL,
  decided_at     INTEGER,
  decline_reason TEXT NOT NULL DEFAULT '',
  target_id      TEXT REFERENCES fulfil_targets (id) ON DELETE SET NULL,
  target_options TEXT NOT NULL DEFAULT '{}',
  item_id        TEXT REFERENCES items (id) ON DELETE SET NULL,
  created_at     INTEGER NOT NULL,
  updated_at     INTEGER NOT NULL,
  available_at   INTEGER
);
CREATE INDEX requests_tmdb ON requests (media_type, tmdb_id);
CREATE INDEX requests_user ON requests (requested_by, created_at);
CREATE INDEX requests_status ON requests (status, created_at);

CREATE TABLE request_seasons (
  request_id    TEXT NOT NULL REFERENCES requests (id) ON DELETE CASCADE,
  season_number INTEGER NOT NULL,
  status        TEXT NOT NULL CHECK (status IN ('pending', 'approved', 'declined', 'processing', 'partial', 'available', 'failed')),
  PRIMARY KEY (request_id, season_number)
);

-- Each time a request is handed to a target.
CREATE TABLE request_fulfilments (
  id              TEXT PRIMARY KEY,
  request_id      TEXT NOT NULL REFERENCES requests (id) ON DELETE CASCADE,
  target_id       TEXT REFERENCES fulfil_targets (id) ON DELETE SET NULL,
  target_name     TEXT NOT NULL DEFAULT '',
  external_ref    TEXT NOT NULL DEFAULT '', -- Radarr movie id, Sonarr series id
  state           TEXT NOT NULL CHECK (state IN ('sent', 'failed', 'downloading', 'downloaded', 'missing')),
  detail          TEXT NOT NULL DEFAULT '',
  last_error      TEXT NOT NULL DEFAULT '',
  created_at      INTEGER NOT NULL,
  last_checked_at INTEGER
);
CREATE INDEX request_fulfilments_request ON request_fulfilments (request_id, created_at);

-- Per-user exceptions to the request rules; NULL means the default.
CREATE TABLE user_request_rules (
  user_id      TEXT PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  can_request  INTEGER,
  auto_approve INTEGER,
  can_4k       INTEGER,
  movie_quota  INTEGER, -- requests per movie_days; 0 is unlimited
  movie_days   INTEGER,
  show_quota   INTEGER, -- seasons per show_days; 0 is unlimited
  show_days    INTEGER,
  updated_at   INTEGER NOT NULL
);

CREATE TABLE issues (
  id          TEXT PRIMARY KEY,
  item_id     TEXT NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  reported_by TEXT REFERENCES users (id) ON DELETE SET NULL,
  kind        TEXT NOT NULL CHECK (kind IN ('video', 'audio', 'subtitle', 'metadata', 'other')),
  body        TEXT NOT NULL DEFAULT '',
  status      TEXT NOT NULL CHECK (status IN ('open', 'resolved')),
  resolved_by TEXT REFERENCES users (id) ON DELETE SET NULL,
  created_at  INTEGER NOT NULL,
  updated_at  INTEGER NOT NULL,
  resolved_at INTEGER
);
CREATE INDEX issues_status ON issues (status, created_at);
CREATE INDEX issues_item ON issues (item_id);

CREATE TABLE issue_comments (
  id         TEXT PRIMARY KEY,
  issue_id   TEXT NOT NULL REFERENCES issues (id) ON DELETE CASCADE,
  user_id    TEXT REFERENCES users (id) ON DELETE SET NULL,
  body       TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE INDEX issue_comments_issue ON issue_comments (issue_id, created_at);

-- Scores from other sites: imdb (0-10), rotten_tomatoes and metacritic (0-100).
CREATE TABLE item_ratings (
  item_id    TEXT NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  source     TEXT NOT NULL CHECK (source IN ('imdb', 'rotten_tomatoes', 'metacritic')),
  value      REAL NOT NULL,
  votes      INTEGER,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (item_id, source)
);

-- +goose Down
DROP TABLE item_ratings;
DROP TABLE issue_comments;
DROP TABLE issues;
DROP TABLE user_request_rules;
DROP TABLE request_fulfilments;
DROP TABLE request_seasons;
DROP TABLE requests;
DROP TABLE fulfil_targets;
