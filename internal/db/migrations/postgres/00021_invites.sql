-- Invite links: an admin's offer of an account with access chosen in
-- advance. Only a hash of the code is kept (the code is shown once); a use
-- is counted in the same transaction that creates the account.
--
-- user_rights holds what an admin (or the invite an account came from)
-- decided for one person beyond their role: downloads, and two-factor
-- sign-in before anything else.

-- +goose Up
CREATE TABLE invites (
  id            uuid PRIMARY KEY,
  code_hash     text NOT NULL UNIQUE,
  created_by    uuid REFERENCES users (id) ON DELETE SET NULL,
  created_at    bigint NOT NULL,
  expires_at    bigint NOT NULL,
  max_uses      integer NOT NULL CHECK (max_uses > 0),
  uses          integer NOT NULL DEFAULT 0,
  revoked_at    bigint,
  note          text NOT NULL DEFAULT '',
  role          text NOT NULL CHECK (role IN ('admin', 'user', 'child')),
  all_libraries boolean NOT NULL DEFAULT true,
  max_age       integer,
  block_unrated boolean NOT NULL DEFAULT false,
  can_download  boolean,
  can_request   boolean,
  require_2fa   boolean NOT NULL DEFAULT false
);

CREATE TABLE invite_libraries (
  invite_id  uuid NOT NULL REFERENCES invites (id) ON DELETE CASCADE,
  library_id uuid NOT NULL REFERENCES libraries (id) ON DELETE CASCADE,
  PRIMARY KEY (invite_id, library_id)
);

CREATE TABLE invite_uses (
  invite_id uuid NOT NULL REFERENCES invites (id) ON DELETE CASCADE,
  user_id   uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  used_at   bigint NOT NULL,
  PRIMARY KEY (invite_id, user_id)
);
CREATE INDEX invite_uses_user ON invite_uses (user_id);

CREATE TABLE user_rights (
  user_id      uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  can_download boolean,
  require_2fa  boolean NOT NULL DEFAULT false,
  updated_at   bigint NOT NULL
);

-- +goose Down
DROP TABLE user_rights;
DROP TABLE invite_uses;
DROP TABLE invite_libraries;
DROP TABLE invites;
