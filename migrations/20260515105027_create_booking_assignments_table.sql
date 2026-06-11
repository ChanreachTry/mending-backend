-- +goose Up
CREATE TABLE booking_assignments (
  id                UUID            PRIMARY KEY DEFAULT uuidv7(),
  booking_id        UUID            NOT NULL,
  technician_id     UUID            NOT NULL,
  assigned_at       TIMESTAMPTZ     NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_booking_assignments_booking FOREIGN KEY (booking_id) REFERENCES bookings(id) ON DELETE CASCADE,
  CONSTRAINT fk_booking_assignments_technician FOREIGN KEY (technician_id) REFERENCES technicians(id) ON DELETE RESTRICT,
  CONSTRAINT uq_booking_assignments_booking_technician UNIQUE (booking_id, technician_id)
);

CREATE INDEX idx_booking_assignments_technician_id ON booking_assignments(technician_id);

-- +goose Down
DROP TABLE booking_assignments;
