-- Intro and credits segments: how sure detection is and how each was found,
-- and which media versions have been analysed. Equivalent to the SQLite file.

-- +goose Up
ALTER TABLE markers ADD COLUMN confidence double precision NOT NULL DEFAULT 1;
ALTER TABLE markers ADD COLUMN detail text NOT NULL DEFAULT '';

CREATE TABLE segment_analysis (
  version_id  uuid PRIMARY KEY REFERENCES media_versions (id) ON DELETE CASCADE,
  signature   text NOT NULL,
  partners    integer NOT NULL,
  result      text NOT NULL,
  analysed_at bigint NOT NULL
);

-- +goose Down
DROP TABLE segment_analysis;
ALTER TABLE markers DROP COLUMN detail;
ALTER TABLE markers DROP COLUMN confidence;
