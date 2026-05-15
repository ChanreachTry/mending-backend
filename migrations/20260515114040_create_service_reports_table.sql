-- +goose Up
CREATE TABLE service_reports (
  id              UUID      PRIMARY KEY DEFAULT uuidv7(),
  booking_id      UUID      NOT NULL,
  technician_id   UUID      NOT NULL,
  report          TEXT      NOT NULL,
  created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_service_reports_booking FOREIGN KEY (booking_id) REFERENCES bookings(id) ON DELETE CASCADE,
  CONSTRAINT fk_service_reports_technician FOREIGN KEY (technician_id) REFERENCES technicians(id) ON DELETE SET NULL
);

-- +goose Down
DROP TABLE service_reports;
