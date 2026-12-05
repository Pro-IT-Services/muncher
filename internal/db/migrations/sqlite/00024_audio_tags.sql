-- What a song file's tags say about its sound: ReplayGain (track and album
-- gain in dB, peaks as a fraction of full scale) and the encoder's delay and
-- padding for gapless playback. One row per audio file; NULL means the tag
-- was not there. Equivalent to the PostgreSQL file.

-- +goose Up
CREATE TABLE file_audio (
  file_id         TEXT PRIMARY KEY REFERENCES media_files (id) ON DELETE CASCADE,
  track_gain      REAL,
  track_peak      REAL,
  album_gain      REAL,
  album_peak      REAL,
  delay_samples   INTEGER,
  padding_samples INTEGER,
  samples         INTEGER,
  has_lyrics      INTEGER NOT NULL DEFAULT 0, -- the tags hold lyrics
  sidecar_lyrics  INTEGER NOT NULL DEFAULT 0, -- a .lrc or .txt lies beside the song (seen at scan)
  updated_at      INTEGER NOT NULL
);

-- +goose Down
DROP TABLE file_audio;
