-- +goose Up
CREATE TABLE review_replies (
  id            UUID            PRIMARY KEY DEFAULT uuidv7(),
  review_id     UUID            NOT NULL UNIQUE,
  owner_id      UUID            NOT NULL,
  comment       TEXT            NOT NULL,
  created_at    TIMESTAMPTZ     NOT NULL DEFAULT NOW(),
  updated_at    TIMESTAMPTZ     NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_review_replies_review FOREIGN KEY (review_id) REFERENCES reviews(id) ON DELETE CASCADE,
  CONSTRAINT fk_review_replies_owner FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE INDEX idx_review_replies_review_id ON review_replies(review_id);
CREATE INDEX idx_review_replies_owner_id ON review_replies(owner_id);

CREATE TRIGGER trg_review_replies_set_updated_at
BEFORE UPDATE ON review_replies
FOR EACH ROW
EXECUTE FUNCTION update_updated_at_column();

-- +goose Down
DROP TABLE review_replies;
