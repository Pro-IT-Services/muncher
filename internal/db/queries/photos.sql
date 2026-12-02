-- Photos: what a photo's EXIF data says, and where it was taken.

-- name: UpsertPhotoInfo :exec
INSERT INTO photo_info (item_id, taken_at, width, height, orientation, format, camera_make, camera_model, lens, exposure,
                        aperture, iso, focal_mm, latitude, longitude, altitude, city, region, country, country_code, updated_at)
VALUES (sqlc.arg(item_id), sqlc.arg(taken_at), sqlc.narg(width), sqlc.narg(height), sqlc.arg(orientation), sqlc.arg(format),
        sqlc.arg(camera_make), sqlc.arg(camera_model), sqlc.arg(lens), sqlc.arg(exposure), sqlc.narg(aperture), sqlc.narg(iso),
        sqlc.narg(focal_mm), sqlc.narg(latitude), sqlc.narg(longitude), sqlc.narg(altitude), sqlc.arg(city), sqlc.arg(region),
        sqlc.arg(country), sqlc.arg(country_code), sqlc.arg(updated_at))
ON CONFLICT (item_id) DO UPDATE
SET taken_at = excluded.taken_at, width = excluded.width, height = excluded.height, orientation = excluded.orientation,
    format = excluded.format, camera_make = excluded.camera_make, camera_model = excluded.camera_model, lens = excluded.lens,
    exposure = excluded.exposure, aperture = excluded.aperture, iso = excluded.iso, focal_mm = excluded.focal_mm,
    latitude = excluded.latitude, longitude = excluded.longitude, altitude = excluded.altitude, city = excluded.city,
    region = excluded.region, country = excluded.country, country_code = excluded.country_code, updated_at = excluded.updated_at;

-- name: GetPhotoInfo :one
SELECT * FROM photo_info WHERE item_id = sqlc.arg(item_id);

-- Where a library's photos the viewer may see were taken, with the newest
-- photo of each place.
-- name: ListPhotoPlaces :many
SELECT p.country, p.country_code, p.region, p.city, COUNT(*) AS photos,
       CAST(MAX(i.premiere_date || '|' || CAST(i.id AS TEXT)) AS TEXT) AS newest
FROM photo_info p
JOIN items i ON i.id = p.item_id
WHERE i.library_id = sqlc.arg(library_id) AND i.available = TRUE AND p.country <> ''
  AND EXISTS (SELECT 1 FROM users v WHERE v.id = sqlc.arg(user_id)
        AND (v.role IN ('owner', 'admin') OR (
             (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
                                                WHERE vl.user_id = v.id AND vl.library_id = i.library_id))
             AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i.show_id, i.id)),
                    CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age))))
GROUP BY p.country, p.country_code, p.region, p.city
ORDER BY p.country, p.region, p.city;

-- How many photos and videos of a library the viewer may see each month holds.
-- name: ListPhotoMonths :many
SELECT CAST(substr(i.premiere_date, 1, 7) AS TEXT) AS month, COUNT(*) AS items
FROM items i
WHERE i.library_id = sqlc.arg(library_id) AND i.available = TRUE AND i.kind IN ('photo', 'homevideo')
  AND length(i.premiere_date) >= 7
  AND EXISTS (SELECT 1 FROM users v WHERE v.id = sqlc.arg(user_id)
        AND (v.role IN ('owner', 'admin') OR (
             (v.all_libraries = TRUE OR EXISTS (SELECT 1 FROM user_libraries vl
                                                WHERE vl.user_id = v.id AND vl.library_id = i.library_id))
             AND (v.max_age IS NULL OR COALESCE((SELECT t.content_age FROM items t WHERE t.id = COALESCE(i.show_id, i.id)),
                    CASE WHEN v.block_unrated = TRUE THEN 1000 ELSE 0 END) <= v.max_age))))
GROUP BY substr(i.premiere_date, 1, 7)
ORDER BY month DESC;
