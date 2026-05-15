-- +goose Up
CREATE TYPE service_type ENUM ('standard', 'diagnostic');

CREATE TABLE booking_services (
  id                  UUID            PRIMARY KEY DEFAULT uuidv7(),
  booking_id          UUID            NOT NULL,
  service_id          UUID            NOT NULL,
  service_name        VARCHAR(255)    NOT NULL,
  service_price       NUMERIC(10, 2)  NOT NULL,
  service_type        service_type    NOT NULL,
  quantity            INTEGER         NOT NULL DEFAULT 1,
  estimated_duration  INTEGER         NOT NULL, -- in minutes
  customer_note       TEXT,
  is_addon            BOOLEAN         NOT NULL DEFAULT FALSE,
  added_at            TIMESTAMPTZ     NOT NULL DEFAULT now(),

  CONSTRAINT fk_booking_services_booking FOREIGN KEY (booking_id) REFERENCES bookings(id) ON DELETE CASCADE,
  CONSTRAINT fk_booking_services_service FOREIGN KEY (service_id) REFERENCES services(id) ON DELETE SET NULL,
  CONSTRAINT ck_booking_services_type CHECK (service_type IN ('standard', 'diagnostic')),
  CONSTRAINT ck_booking_services_quantity CHECK (quantity > 0),
  CONSTRAINT ck_booking_services_duration CHECK (estimated_duration > 0),
);

CREATE INDEX idx_booking_services_booking_id ON booking_services(booking_id);
CREATE INDEX idx_booking_services_service_id ON booking_services(service_id);

-- +goose Down
DROP TABLE booking_services;
