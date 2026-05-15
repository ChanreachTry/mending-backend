-- +goose Up
CREATE TABLE review_replies (
  id            UUID            PRIMARY KEY DEFAULT uuidv7(),
  review_id     UUID            NOT NULL,
  owner_id      UUID            NOT NULL,
  comment       TEXT            NOT NULL,
  created_at    TIMESTAMPTZ     NOT NULL DEFAULT NOW(),
  updated_at    TIMESTAMPTZ     NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_review_replies_review FOREIGN KEY (review_id) REFERENCES reviews(id) ON DELETE CASCADE,
  CONSTRAINT fk_review_replies_owner FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE review_replies;
