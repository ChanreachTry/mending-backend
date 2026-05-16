-- +goose Up
CREATE TABLE bookings (
  id                          UUID                PRIMARY KEY DEFAULT uuidv7(),
  customer_id                 UUID                NOT NULL,
  shop_id                     UUID                NOT NULL,
  type                        booking_type        NOT NULL,
  status                      booking_status      NOT NULL DEFAULT 'pending',
  scheduled_time              TIMESTAMPTZ         NOT NULL,
  total_estimated_duration    INTEGER             NOT NULL,
  address_line                VARCHAR(255),
  address_note                TEXT,
  province                    VARCHAR(100),
  latitude                    DECIMAL(10, 8),
  longitude                   DECIMAL(11, 8),
  cancellation_reason         TEXT,
  created_at                  TIMESTAMPTZ         NOT NULL DEFAULT now(),
  updated_at                  TIMESTAMPTZ         NOT NULL DEFAULT now(),

  CONSTRAINT fk_bookings_customer FOREIGN KEY (customer_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT fk_bookings_shop FOREIGN KEY (shop_id) REFERENCES shops(id) ON DELETE CASCADE,
  CONSTRAINT ck_bookings_duration CHECK (total_estimated_duration > 0),
  CONSTRAINT ck_bookings_location CHECK (latitude BETWEEN -90 AND 90 AND longitude BETWEEN -180 AND 180),
  CONSTRAINT ck_bookings_address CHECK (
    type = 'in_store' OR (
      type = 'on_site' AND address_line IS NOT NULL AND province IS NOT NULL AND latitude IS NOT NULL AND longitude IS NOT NULL
    )
  )
);

CREATE INDEX idx_bookings_customer_id ON bookings(customer_id);
CREATE INDEX idx_bookings_shop_id_status ON bookings(shop_id, status);
CREATE INDEX idx_bookings_shop_id_scheduled_time ON bookings(shop_id, scheduled_time);

CREATE TRIGGER trg_bookings_set_updated_at
BEFORE UPDATE ON bookings
FOR EACH ROW
EXECUTE FUNCTION update_updated_at_column();

-- +goose Down
DROP TABLE bookings;
