-- Languages: each user's language (asked at first sign-in; '' = not chosen
-- yet, the server's default applies), and titles, descriptions and taglines
-- in the other languages people use. The items table keeps the server's
-- default language. Equivalent to the SQLite file.

-- +goose Up
ALTER TABLE users ADD COLUMN language TEXT NOT NULL DEFAULT '';

CREATE TABLE item_translations (
  item_id  uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  language TEXT NOT NULL, -- two-letter code: sk, cs, en …
  title    TEXT NOT NULL DEFAULT '',
  overview TEXT NOT NULL DEFAULT '',
  tagline  TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (item_id, language)
);

-- +goose Down
DROP TABLE item_translations;
ALTER TABLE users DROP COLUMN language;
