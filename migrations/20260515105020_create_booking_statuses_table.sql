-- +goose Up
CREATE TYPE booking_status AS ENUM ('pending', 'confirmed', 'in_progress', 'completed', 'cancelled');

CREATE TABLE booking_statuses (
  id            UUID              PRIMARY KEY DEFAULT uuidv7(),
  booking_id    UUID              NOT NULL,
  changed_by    UUID              NOT NULL,
  status        booking_status    NOT NULL,
  note          TEXT,
  created_at    TIMESTAMPTZ       NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_booking_statuses_booking FOREIGN KEY (booking_id) REFERENCES bookings(id) ON DELETE CASCADE,
  CONSTRAINT fk_booking_statuses_user FOREIGN KEY (changed_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT ck_booking_statuses_status CHECK (status IN ('pending', 'confirmed', 'in_progress', 'completed', 'cancelled'))
);

CREATE INDEX idx_booking_statuses_booking_id ON booking_statuses(booking_id);
CREATE INDEX idx_booking_statuses_changed_by ON booking_statuses(changed_by);

-- +goose Down
DROP TABLE booking_statuses;
DROP TYPE booking_status;
