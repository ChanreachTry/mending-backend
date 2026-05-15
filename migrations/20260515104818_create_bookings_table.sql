-- +goose Up
CREATE TYPE booking_type ENUM ('in_store', 'on_site');
CREATE TYPE booking_status ENUM ('pending', 'confirmed', 'rejected', 'completed', 'cancelled');

CREATE TABLE bookings (
  id                        UUID            PRIMARY KEY DEFAULT uuidv7(),
  customer_id               UUID            NOT NULL,
  shop_id                   UUID            NOT NULL,
  type                      booking_type    NOT NULL,
  status                    booking_status  NOT NULL,
  scheduled_time            TIMESTAMPTZ     NOT NULL,
  total_estimated_duration  INTEGER         NOT NULL,
  address_line              VARCHAR(255)    NOT NULL,
  address_note              TEXT,
  latitude                  DECIMAL(10, 8)  NOT NULL,
  longitude                 DECIMAL(11, 8)  NOT NULL,
  cancellation_reason       TEXT,
  created_at                TIMESTAMPTZ     NOT NULL DEFAULT now(),
  updated_at                TIMESTAMPTZ     NOT NULL DEFAULT now(),

  CONSTRAINT fk_bookings_customer FOREIGN KEY (customer_id) REFERENCES customers(id) ON DELETE CASCADE,
  CONSTRAINT fk_bookings_shop FOREIGN KEY (shop_id) REFERENCES shops(id) ON DELETE CASCADE,
  CONSTRAINT ck_bookings_status CHECK (status IN ('pending', 'confirmed', 'rejected', 'completed', 'cancelled')),
  CONSTRAINT ck_bookings_type CHECK (type IN ('in_store', 'on_site')),
  CONSTRAINT ck_bookings_duration CHECK (total_estimated_duration > 0),
  CONSTRAINT ck_bookings_latitude CHECK (latitude BETWEEN -90 AND 90),
  CONSTRAINT ck_bookings_longitude CHECK (longitude BETWEEN -180 AND 180)
);

CREATE INDEX idx_bookings_customer_id ON bookings(customer_id);
CREATE INDEX idx_bookings_shop_id ON bookings(shop_id);
CREATE INDEX idx_bookings_status ON bookings(status);
CREATE INDEX idx_bookings_scheduled_time ON bookings(scheduled_time);

-- +goose Down
DROP TABLE bookings;
