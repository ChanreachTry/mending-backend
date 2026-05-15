-- +goose Up
CREATE TABLE review_images (
  id            UUID            PRIMARY KEY DEFAULT uuidv7(),
  review_id     UUID            NOT NULL,
  image_url     TEXT            NOT NULL,
  sort_order    INTEGER         NOT NULL DEFAULT 1,

  CONSTRAINT fk_review_images_review FOREIGN KEY (review_id) REFERENCES reviews(id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE review_images;
