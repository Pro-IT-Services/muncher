-- What a song file's tags say about its sound: ReplayGain (track and album
-- gain in dB, peaks as a fraction of full scale) and the encoder's delay and
-- padding for gapless playback. One row per audio file; NULL means the tag
-- was not there. Equivalent to the SQLite file.

-- +goose Up
CREATE TABLE file_audio (
  file_id         uuid PRIMARY KEY REFERENCES media_files (id) ON DELETE CASCADE,
  track_gain      double precision,
  track_peak      double precision,
  album_gain      double precision,
  album_peak      double precision,
  delay_samples   integer,
  padding_samples integer,
  samples         bigint,
  has_lyrics      boolean NOT NULL DEFAULT false, -- the tags hold lyrics
  sidecar_lyrics  boolean NOT NULL DEFAULT false, -- a .lrc or .txt lies beside the song (seen at scan)
  updated_at      bigint NOT NULL
);

-- +goose Down
DROP TABLE file_audio;
