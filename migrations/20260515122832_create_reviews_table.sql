-- +goose Up
CREATE TABLE reviews (
  id            UUID            PRIMARY KEY DEFAULT uuidv7(),
  booking_id    UUID            NOT NULL,
  rating        SMALLINT        NOT NULL,
  comment       TEXT,
  created_at    TIMESTAMPTZ     NOT NULL DEFAULT NOW(),
  updated_at    TIMESTAMPTZ     NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_reviews_booking FOREIGN KEY (booking_id) REFERENCES bookings(id) ON DELETE CASCADE,
  CONSTRAINT ck_reviews_rating CHECK (rating BETWEEN 1 AND 5)
);

-- +goose Down
DROP TABLE reviews;
