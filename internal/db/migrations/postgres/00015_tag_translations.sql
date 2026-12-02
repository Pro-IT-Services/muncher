-- Genre names in the other languages people use (TMDb's genre lists). tags
-- keeps the server's default language. Equivalent to the SQLite file.

-- +goose Up
CREATE TABLE tag_translations (
  tag_id   uuid NOT NULL REFERENCES tags (id) ON DELETE CASCADE,
  language TEXT NOT NULL, -- two-letter code: sk, cs, en …
  name     TEXT NOT NULL,
  PRIMARY KEY (tag_id, language)
);

-- +goose Down
DROP TABLE tag_translations;
