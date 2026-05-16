-- +goose Up
CREATE TABLE booking_service_logs (
  id                    UUID                    PRIMARY KEY DEFAULT uuidv7(),
  booking_service_id    UUID                      NOT NULL,
  technician_id         UUID,
  status                booking_service_status    NOT NULL,
  note                  TEXT,
  created_at            TIMESTAMPTZ               NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_booking_service_logs_booking_service FOREIGN KEY (booking_service_id) REFERENCES booking_services(id) ON DELETE CASCADE,
  CONSTRAINT fk_booking_service_logs_technician FOREIGN KEY (technician_id) REFERENCES technicians(id) ON DELETE SET NULL
);

CREATE INDEX idx_booking_service_logs_booking_service_id ON booking_service_logs(booking_service_id);

-- +goose Down
DROP TABLE booking_service_logs;
