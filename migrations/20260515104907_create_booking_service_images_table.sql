-- +goose Up
CREATE TABLE booking_service_images (
  id                    UUID            PRIMARY KEY DEFAULT uuidv7(),
  booking_service_id    UUID            NOT NULL,
  image_url             TEXT            NOT NULL,
  uploaded_at           TIMESTAMPTZ     NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_booking_service_images_booking_service FOREIGN KEY (booking_service_id) REFERENCES booking_services(id) ON DELETE CASCADE
);

CREATE INDEX idx_booking_service_images_booking_service_id ON booking_service_images(booking_service_id);

-- +goose Down
DROP TABLE booking_service_images;
