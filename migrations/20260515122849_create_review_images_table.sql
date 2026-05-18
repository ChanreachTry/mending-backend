-- +goose Up
CREATE TABLE review_images (
  id              UUID            PRIMARY KEY DEFAULT uuidv7(),
  review_id       UUID            NOT NULL,
  image_url       TEXT            NOT NULL,
  sort_order      INTEGER         NOT NULL DEFAULT 1,
  uploaded_at     TIMESTAMPTZ     NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_review_images_review FOREIGN KEY (review_id) REFERENCES reviews(id) ON DELETE CASCADE,
  CONSTRAINT ck_review_images_sort_order CHECK (sort_order >= 1)
);

CREATE INDEX idx_review_images_review_id ON review_images(review_id);

-- +goose Down
DROP TABLE review_images;
