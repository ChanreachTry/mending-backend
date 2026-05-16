-- +goose Up
CREATE TABLE customer_addresses (
  id              UUID              PRIMARY KEY DEFAULT uuidv7(),
  user_id         UUID              NOT NULL,
  label           VARCHAR(50)       NOT NULL,
  address_line    TEXT              NOT NULL,
  latitude        DECIMAL(10, 8)    NOT NULL,
  longitude       DECIMAL(11, 8)    NOT NULL,
  is_default      BOOLEAN           NOT NULL DEFAULT FALSE,
  created_at      TIMESTAMPTZ       NOT NULL DEFAULT NOW(),
  updated_at      TIMESTAMPTZ       NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_customer_addresses_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT uq_customer_addresses_user_label UNIQUE (user_id, label),
  CONSTRAINT ck_customer_addresses_location CHECK (latitude BETWEEN -90 AND 90 AND longitude BETWEEN -180 AND 180)
);

CREATE UNIQUE INDEX idx_customer_addresses_user_default
ON customer_addresses(user_id)
WHERE is_default;

CREATE TRIGGER trg_customer_addresses_set_updated_at
BEFORE UPDATE ON customer_addresses
FOR EACH ROW
EXECUTE FUNCTION update_updated_at_column();

-- +goose Down
DROP TABLE customer_addresses;
