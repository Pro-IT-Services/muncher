-- Photos: photo libraries hold folders (photo albums), photos and home
-- videos. A photo's details from its EXIF data, and where it was taken,
-- are in photo_info. Equivalent to the SQLite file.

-- +goose Up
INSERT INTO library_kinds (kind) VALUES ('photo');
INSERT INTO item_kinds (kind) VALUES ('photoalbum'), ('photo'), ('homevideo');

CREATE TABLE photo_info (
  item_id      uuid PRIMARY KEY REFERENCES items (id) ON DELETE CASCADE,
  taken_at     text NOT NULL DEFAULT '', -- local time as the camera kept it: YYYY-MM-DDTHH:MM:SS
  width        integer,
  height       integer,
  orientation  integer NOT NULL DEFAULT 1, -- EXIF orientation, 1 to 8
  format       text NOT NULL DEFAULT '',  -- jpeg, png, webp, gif, heic, raw …
  camera_make  text NOT NULL DEFAULT '',
  camera_model text NOT NULL DEFAULT '',
  lens         text NOT NULL DEFAULT '',
  exposure     text NOT NULL DEFAULT '', -- "1/250"
  aperture     double precision,
  iso          integer,
  focal_mm     double precision,
  latitude     double precision,
  longitude    double precision,
  altitude     double precision,
  city         text NOT NULL DEFAULT '',
  region       text NOT NULL DEFAULT '',
  country      text NOT NULL DEFAULT '',
  country_code text NOT NULL DEFAULT '',
  updated_at   bigint NOT NULL
);
CREATE INDEX photo_info_place ON photo_info (country, region, city);

-- +goose Down
DROP TABLE photo_info;
DELETE FROM libraries WHERE kind = 'photo';
DELETE FROM item_kinds WHERE kind IN ('photoalbum', 'photo', 'homevideo');
DELETE FROM library_kinds WHERE kind = 'photo';
