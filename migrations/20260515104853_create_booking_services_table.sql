-- +goose Up
CREATE TABLE booking_services (
  id                    UUID                      PRIMARY KEY DEFAULT uuidv7(),
  booking_id            UUID                      NOT NULL,
  service_id            UUID,
  service_name          VARCHAR(255)              NOT NULL,
  pricing_mode          pricing_mode              NOT NULL,
  min_price             NUMERIC(10, 2)            NOT NULL,
  max_price             NUMERIC(10, 2),
  service_type          service_type              NOT NULL,
  quantity              INTEGER                   NOT NULL DEFAULT 1,
  estimated_duration    INTEGER                   NOT NULL,
  customer_note         TEXT,
  status                booking_service_status    NOT NULL DEFAULT 'pending',
  is_addon              BOOLEAN                   NOT NULL DEFAULT FALSE,
  added_at              TIMESTAMPTZ               NOT NULL DEFAULT now(),
  updated_at            TIMESTAMPTZ               NOT NULL DEFAULT now(),

  CONSTRAINT fk_booking_services_booking FOREIGN KEY (booking_id) REFERENCES bookings(id) ON DELETE CASCADE,
  CONSTRAINT fk_booking_services_service FOREIGN KEY (service_id) REFERENCES services(id) ON DELETE SET NULL,
  CONSTRAINT ck_booking_services_price CHECK (
    (min_price >= 0) AND (
      (pricing_mode = 'fixed' AND max_price IS NULL) OR
      (pricing_mode = 'range' AND max_price IS NOT NULL AND max_price > min_price)
    )
  ),
  CONSTRAINT ck_booking_services_quantity CHECK (quantity > 0),
  CONSTRAINT ck_booking_services_duration CHECK (estimated_duration > 0)
);

CREATE INDEX idx_booking_services_booking_id ON booking_services(booking_id);
CREATE INDEX idx_booking_services_service_id ON booking_services(service_id);

CREATE TRIGGER trg_booking_services_set_updated_at
BEFORE UPDATE ON booking_services
FOR EACH ROW
EXECUTE FUNCTION update_updated_at_column();

-- +goose Down
DROP TABLE booking_services;
