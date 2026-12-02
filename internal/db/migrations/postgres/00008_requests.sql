-- Requests: users ask for movies and shows, admins approve them, and
-- approved requests go to Radarr, Sonarr or a webhook. Issues: users report
-- problems with titles. Ratings from other sites (OMDb). Equivalent to the
-- SQLite file.

-- +goose Up
CREATE TABLE fulfil_targets (
  id         uuid PRIMARY KEY,
  kind       text NOT NULL CHECK (kind IN ('radarr', 'sonarr', 'webhook')),
  name       text NOT NULL,
  base_url   text NOT NULL,
  -- API key (Radarr, Sonarr) or signing secret (webhook), encrypted.
  secret_enc text NOT NULL DEFAULT '',
  is_4k      boolean NOT NULL DEFAULT false,
  is_default boolean NOT NULL DEFAULT false,
  enabled    boolean NOT NULL DEFAULT true,
  -- Quality profile, root folder, tags, search on add …
  options    jsonb NOT NULL DEFAULT '{}',
  created_at bigint NOT NULL,
  updated_at bigint NOT NULL
);

CREATE TABLE requests (
  id             uuid PRIMARY KEY,
  requested_by   uuid REFERENCES users (id) ON DELETE SET NULL,
  media_type     text NOT NULL CHECK (media_type IN ('movie', 'show')),
  tmdb_id        integer NOT NULL,
  tvdb_id        integer,
  imdb_id        text NOT NULL DEFAULT '',
  title          text NOT NULL,
  year           integer,
  poster_path    text NOT NULL DEFAULT '', -- TMDb image path, e.g. /abc.jpg
  is_4k          boolean NOT NULL DEFAULT false,
  status         text NOT NULL CHECK (status IN ('pending', 'approved', 'declined', 'processing', 'partial', 'available', 'failed')),
  note           text NOT NULL DEFAULT '',
  decided_by     uuid REFERENCES users (id) ON DELETE SET NULL,
  decided_at     bigint,
  decline_reason text NOT NULL DEFAULT '',
  target_id      uuid REFERENCES fulfil_targets (id) ON DELETE SET NULL,
  target_options jsonb NOT NULL DEFAULT '{}',
  item_id        uuid REFERENCES items (id) ON DELETE SET NULL,
  created_at     bigint NOT NULL,
  updated_at     bigint NOT NULL,
  available_at   bigint
);
CREATE INDEX requests_tmdb ON requests (media_type, tmdb_id);
CREATE INDEX requests_user ON requests (requested_by, created_at);
CREATE INDEX requests_status ON requests (status, created_at);

CREATE TABLE request_seasons (
  request_id    uuid NOT NULL REFERENCES requests (id) ON DELETE CASCADE,
  season_number integer NOT NULL,
  status        text NOT NULL CHECK (status IN ('pending', 'approved', 'declined', 'processing', 'partial', 'available', 'failed')),
  PRIMARY KEY (request_id, season_number)
);

-- Each time a request is handed to a target.
CREATE TABLE request_fulfilments (
  id              uuid PRIMARY KEY,
  request_id      uuid NOT NULL REFERENCES requests (id) ON DELETE CASCADE,
  target_id       uuid REFERENCES fulfil_targets (id) ON DELETE SET NULL,
  target_name     text NOT NULL DEFAULT '',
  external_ref    text NOT NULL DEFAULT '', -- Radarr movie id, Sonarr series id
  state           text NOT NULL CHECK (state IN ('sent', 'failed', 'downloading', 'downloaded', 'missing')),
  detail          text NOT NULL DEFAULT '',
  last_error      text NOT NULL DEFAULT '',
  created_at      bigint NOT NULL,
  last_checked_at bigint
);
CREATE INDEX request_fulfilments_request ON request_fulfilments (request_id, created_at);

-- Per-user exceptions to the request rules; NULL means the default.
CREATE TABLE user_request_rules (
  user_id      uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  can_request  boolean,
  auto_approve boolean,
  can_4k       boolean,
  movie_quota  integer, -- requests per movie_days; 0 is unlimited
  movie_days   integer,
  show_quota   integer, -- seasons per show_days; 0 is unlimited
  show_days    integer,
  updated_at   bigint NOT NULL
);

CREATE TABLE issues (
  id          uuid PRIMARY KEY,
  item_id     uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  reported_by uuid REFERENCES users (id) ON DELETE SET NULL,
  kind        text NOT NULL CHECK (kind IN ('video', 'audio', 'subtitle', 'metadata', 'other')),
  body        text NOT NULL DEFAULT '',
  status      text NOT NULL CHECK (status IN ('open', 'resolved')),
  resolved_by uuid REFERENCES users (id) ON DELETE SET NULL,
  created_at  bigint NOT NULL,
  updated_at  bigint NOT NULL,
  resolved_at bigint
);
CREATE INDEX issues_status ON issues (status, created_at);
CREATE INDEX issues_item ON issues (item_id);

CREATE TABLE issue_comments (
  id         uuid PRIMARY KEY,
  issue_id   uuid NOT NULL REFERENCES issues (id) ON DELETE CASCADE,
  user_id    uuid REFERENCES users (id) ON DELETE SET NULL,
  body       text NOT NULL,
  created_at bigint NOT NULL
);
CREATE INDEX issue_comments_issue ON issue_comments (issue_id, created_at);

-- Scores from other sites: imdb (0-10), rotten_tomatoes and metacritic (0-100).
CREATE TABLE item_ratings (
  item_id    uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  source     text NOT NULL CHECK (source IN ('imdb', 'rotten_tomatoes', 'metacritic')),
  value      double precision NOT NULL,
  votes      integer,
  updated_at bigint NOT NULL,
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
