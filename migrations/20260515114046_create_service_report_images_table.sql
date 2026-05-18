-- +goose Up
CREATE TABLE service_report_images (
  id                    UUID            PRIMARY KEY DEFAULT uuidv7(),
  service_report_id     UUID            NOT NULL,
  booking_service_id    UUID            NOT NULL,
  image_url             TEXT            NOT NULL,
  description           TEXT,
  uploaded_at           TIMESTAMPTZ     NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_service_report_images_service_report FOREIGN KEY (service_report_id) REFERENCES service_reports(id) ON DELETE CASCADE,
  CONSTRAINT fk_service_report_images_booking_service FOREIGN KEY (booking_service_id) REFERENCES booking_services(id) ON DELETE CASCADE
);

CREATE INDEX idx_service_report_images_service_report_id ON service_report_images(service_report_id);

-- +goose Down
DROP TABLE service_report_images;
