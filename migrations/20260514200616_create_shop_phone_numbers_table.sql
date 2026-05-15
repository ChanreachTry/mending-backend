-- +goose Up
CREATE TABLE shop_phone_numbers (
  id            UUID        PRIMARY KEY DEFAULT uuidv7(),
  shop_id       UUID        NOT NULL REFERENCES shops(id) ON DELETE CASCADE,
  phone_number  VARCHAR(20) NOT NULL,
  label         VARCHAR(50),
  sort_order    INTEGER     NOT NULL DEFAULT 0 CHECK (sort_order >= 0)
);

CREATE INDEX idx_shop_phone_numbers_shop_id
ON shop_phone_numbers(shop_id);

-- +goose Down
DROP TABLE shop_phone_numbers;
