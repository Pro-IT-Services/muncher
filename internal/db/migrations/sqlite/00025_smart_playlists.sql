-- Smart playlists: a playlist with rules keeps them here as JSON (validated
-- by the server before it is stored) and has no entries; its songs are worked
-- out when it is read. An empty string is a playlist of the person's own
-- picking. Equivalent to the PostgreSQL file.
--
-- The rules are text in both databases, not jsonb in PostgreSQL: nothing
-- queries inside them, and a backup then restores them byte for byte (the
-- backup spec lists the column as text).

-- +goose Up
ALTER TABLE playlists ADD COLUMN rules TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE playlists DROP COLUMN rules;
