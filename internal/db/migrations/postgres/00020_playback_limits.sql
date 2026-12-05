-- Ceilings on the quality a person may stream at, set by an admin, for
-- connections from the home network and from outside: "" for none,
-- otherwise a level of the player's quality list ("1080p", "720p",
-- "720p-low", "480p"). The person's own defaults live in their prefs and
-- may be lower than a ceiling, never higher.

-- +goose Up
ALTER TABLE users ADD COLUMN max_quality_home TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN max_quality_away TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE users DROP COLUMN max_quality_away;
ALTER TABLE users DROP COLUMN max_quality_home;
