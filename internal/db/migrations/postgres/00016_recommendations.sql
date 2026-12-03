-- Personal recommendations: titles a person said they are not interested
-- in. Recommendations leave them out and steer away from what they share.
-- Everything else the recommender uses (watch state, metadata) is already
-- stored; its index lives in memory. Equivalent to the SQLite file.

-- +goose Up
CREATE TABLE user_item_feedback (
  user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  item_id    uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
  feedback   TEXT NOT NULL CHECK (feedback IN ('not_interested')),
  created_at bigint NOT NULL,
  PRIMARY KEY (user_id, item_id)
);

-- +goose Down
DROP TABLE user_item_feedback;
