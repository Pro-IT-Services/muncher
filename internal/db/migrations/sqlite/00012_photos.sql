-- Photos: photo libraries hold folders (photo albums), photos and home
-- videos. A photo's details from its EXIF data, and where it was taken,
-- are in photo_info. Equivalent to the PostgreSQL file.

-- +goose Up
INSERT INTO library_kinds (kind) VALUES ('photo');
INSERT INTO item_kinds (kind) VALUES ('photoalbum'), ('photo'), ('homevideo');

CREATE TABLE photo_info (
  item_id      TEXT PRIMARY KEY REFERENCES items (id) ON DELETE CASCADE,
  taken_at     TEXT NOT NULL DEFAULT '', -- local time as the camera kept it: YYYY-MM-DDTHH:MM:SS
  width        INTEGER,
  height       INTEGER,
  orientation  INTEGER NOT NULL DEFAULT 1, -- EXIF orientation, 1 to 8
  format       TEXT NOT NULL DEFAULT '',  -- jpeg, png, webp, gif, heic, raw …
  camera_make  TEXT NOT NULL DEFAULT '',
  camera_model TEXT NOT NULL DEFAULT '',
  lens         TEXT NOT NULL DEFAULT '',
  exposure     TEXT NOT NULL DEFAULT '', -- "1/250"
  aperture     REAL,
  iso          INTEGER,
  focal_mm     REAL,
  latitude     REAL,
  longitude    REAL,
  altitude     REAL,
  city         TEXT NOT NULL DEFAULT '',
  region       TEXT NOT NULL DEFAULT '',
  country      TEXT NOT NULL DEFAULT '',
  country_code TEXT NOT NULL DEFAULT '',
  updated_at   INTEGER NOT NULL
);
CREATE INDEX photo_info_place ON photo_info (country, region, city);

-- +goose Down
DROP TABLE photo_info;
DELETE FROM libraries WHERE kind = 'photo';
DELETE FROM item_kinds WHERE kind IN ('photoalbum', 'photo', 'homevideo');
DELETE FROM library_kinds WHERE kind = 'photo';
