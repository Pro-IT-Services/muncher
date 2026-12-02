-- Anime and documentary libraries: "mixed" video libraries that hold
-- movies and shows together. Anime gets its details from AniList.

-- +goose Up
INSERT INTO library_kinds (kind) VALUES ('anime'), ('documentary');

-- +goose Down
DELETE FROM libraries WHERE kind IN ('anime', 'documentary');
DELETE FROM library_kinds WHERE kind IN ('anime', 'documentary');
