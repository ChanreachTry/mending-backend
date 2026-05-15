-- +goose Up
CREATE TABLE customer_addresses (
  id            UUID            PRIMARY KEY DEFAULT uuidv7(),
  user_id       UUID            NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  label         VARCHAR(50)     NOT NULL,
  address_line  VARCHAR(255)    NOT NULL,
  address_note  TEXT,
  province      VARCHAR(100)    NOT NULL DEFAULT 'Phnom Penh',
  latitude      DECIMAL(10, 8)  NOT NULL CHECK (latitude BETWEEN -90 AND 90),
  longitude     DECIMAL(11, 8)  NOT NULL CHECK (longitude BETWEEN -180 AND 180),
  is_default    BOOLEAN         NOT NULL DEFAULT FALSE,
  created_at    TIMESTAMPTZ     NOT NULL DEFAULT NOW(),
  updated_at    TIMESTAMPTZ     NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_customer_addresses_user_id ON customer_addresses(user_id);
CREATE UNIQUE INDEX idx_customer_addresses_user_id_default
ON customer_addresses(user_id)
WHERE is_default;

CREATE TRIGGER trg_customer_addresses_set_updated_at
BEFORE UPDATE ON customer_addresses
FOR EACH ROW
EXECUTE FUNCTION update_updated_at_column();

-- +goose Down
DROP TABLE customer_addresses;
