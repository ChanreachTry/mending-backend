-- +goose Up
CREATE TABLE booking_images (
  id                    UUID            PRIMARY KEY DEFAULT uuidv7(),
  booking_id            UUID            NOT NULL,
  image_url             TEXT            NOT NULL,
  uploaded_at           TIMESTAMPTZ     NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_booking_images_booking FOREIGN KEY (booking_id) REFERENCES bookings(id) ON DELETE CASCADE
);

CREATE INDEX idx_booking_images_booking_id ON booking_images(booking_id);

-- +goose Down
DROP TABLE booking_images;
