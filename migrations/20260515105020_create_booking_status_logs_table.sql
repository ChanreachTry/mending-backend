-- +goose Up
CREATE TABLE booking_status_logs (
  id              UUID                PRIMARY KEY DEFAULT uuidv7(),
  booking_id      UUID                NOT NULL,
  status          booking_status      NOT NULL,
  note            TEXT,
  technician_id   UUID,
  created_at      TIMESTAMPTZ         NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_booking_status_logs_booking FOREIGN KEY (booking_id) REFERENCES bookings(id) ON DELETE CASCADE,
  CONSTRAINT fk_booking_status_logs_technician FOREIGN KEY (technician_id) REFERENCES technicians(id) ON DELETE SET NULL
);

CREATE INDEX idx_booking_status_logs_booking_id ON booking_status_logs(booking_id);
CREATE INDEX idx_booking_status_logs_technician_id ON booking_status_logs(technician_id);

-- +goose Down
DROP TABLE booking_status_logs;
