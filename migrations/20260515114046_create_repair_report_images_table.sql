-- +goose Up
CREATE TABLE repair_report_images (
  id                    UUID            PRIMARY KEY DEFAULT uuidv7(),
  repair_report_id     UUID            NOT NULL,
  booking_service_id    UUID            NOT NULL,
  image_url             TEXT            NOT NULL,
  description           TEXT,
  uploaded_at           TIMESTAMPTZ     NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_repair_report_images_repair_report FOREIGN KEY (repair_report_id) REFERENCES repair_reports(id) ON DELETE CASCADE,
  CONSTRAINT fk_repair_report_images_booking_service FOREIGN KEY (booking_service_id) REFERENCES booking_services(id) ON DELETE CASCADE
);

CREATE INDEX idx_repair_report_images_repair_report_id ON repair_report_images(repair_report_id);

-- +goose Down
DROP TABLE repair_report_images;
