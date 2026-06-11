-- +goose Up
CREATE TABLE repair_reports (
  id                UUID            PRIMARY KEY DEFAULT uuidv7(),
  booking_id        UUID            NOT NULL UNIQUE,
  summary           TEXT,
  created_at        TIMESTAMPTZ     NOT NULL DEFAULT NOW(),
  updated_at        TIMESTAMPTZ     NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_repair_reports_booking FOREIGN KEY (booking_id) REFERENCES bookings(id) ON DELETE CASCADE
);

CREATE TRIGGER trg_repair_reports_set_updated_at
BEFORE UPDATE ON repair_reports
FOR EACH ROW
EXECUTE FUNCTION update_updated_at_column();

-- +goose Down
DROP TABLE repair_reports;
