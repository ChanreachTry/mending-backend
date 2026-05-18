-- +goose Up
CREATE SEQUENCE bookings_code_seq START 1;

CREATE TABLE bookings (
  id                          UUID                      PRIMARY KEY DEFAULT uuidv7(),
  code                        VARCHAR(20)               NOT NULL UNIQUE DEFAULT 'BK-' || TO_CHAR(NOW(), 'YYYYMMDD') || '-' || LPAD(nextval('bookings_code_seq')::text, 4, '0'),
  customer_id                 UUID                      NOT NULL,
  shop_id                     UUID                      NOT NULL,
  type                        booking_type              NOT NULL,
  status                      booking_status            NOT NULL DEFAULT 'pending',
  scheduled_time              TIMESTAMPTZ               NOT NULL,
  total_estimated_duration    INTEGER             NOT NULL,
  address_line                TEXT,
  location                    GEOGRAPHY(POINT, 4326),
  cancellation_reason         TEXT,
  created_at                  TIMESTAMPTZ               NOT NULL DEFAULT now(),
  updated_at                  TIMESTAMPTZ               NOT NULL DEFAULT now(),

  CONSTRAINT fk_bookings_customer FOREIGN KEY (customer_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT fk_bookings_shop FOREIGN KEY (shop_id) REFERENCES shops(id) ON DELETE CASCADE,
  CONSTRAINT ck_bookings_duration CHECK (total_estimated_duration > 0),
  CONSTRAINT ck_bookings_address CHECK (
    type = 'in_store' OR (
      type = 'on_site' AND address_line IS NOT NULL AND location IS NOT NULL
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
DROP SEQUENCE bookings_code_seq;
