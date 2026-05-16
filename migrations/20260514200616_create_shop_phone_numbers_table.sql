-- +goose Up
CREATE TABLE shop_phone_numbers (
  id              UUID            PRIMARY KEY DEFAULT uuidv7(),
  shop_id         UUID            NOT NULL,
  phone_number    VARCHAR(20)     NOT NULL,
  label           VARCHAR(50),
  sort_order      INTEGER         NOT NULL DEFAULT 1,

  CONSTRAINT fk_shop_phone_numbers_shop FOREIGN KEY (shop_id) REFERENCES shops(id) ON DELETE CASCADE,
  CONSTRAINT uq_shop_phone_numbers_shop_number UNIQUE (shop_id, phone_number),
  CONSTRAINT ck_shop_phone_numbers_sort_order CHECK (sort_order >= 1)
);

-- +goose Down
DROP TABLE shop_phone_numbers;
