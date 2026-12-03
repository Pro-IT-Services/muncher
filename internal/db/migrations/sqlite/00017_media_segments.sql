-- Intro and credits segments: how sure detection is and how each was found,
-- and which media versions have been analysed, so that a scan's new and
-- changed files are analysed again and nothing else.

-- +goose Up
ALTER TABLE markers ADD COLUMN confidence REAL NOT NULL DEFAULT 1;
ALTER TABLE markers ADD COLUMN detail TEXT NOT NULL DEFAULT '';

CREATE TABLE segment_analysis (
  version_id  TEXT PRIMARY KEY REFERENCES media_versions (id) ON DELETE CASCADE,
  signature   TEXT NOT NULL,    -- the file as it was analysed: id, size, modification time
  partners    INTEGER NOT NULL, -- episodes it was compared with
  result      TEXT NOT NULL,    -- what was found, for admins
  analysed_at INTEGER NOT NULL
);

-- +goose Down
DROP TABLE segment_analysis;
ALTER TABLE markers DROP COLUMN detail;
ALTER TABLE markers DROP COLUMN confidence;
