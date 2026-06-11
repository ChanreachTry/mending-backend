-- +goose Up
CREATE TABLE shop_operating_hours (
  id              UUID          PRIMARY KEY DEFAULT uuidv7(),
  shop_id         UUID          NOT NULL,
  day_of_week     SMALLINT      NOT NULL,
  open_time       TIME,
  close_time      TIME,
  is_closed       BOOLEAN       NOT NULL DEFAULT FALSE,

  CONSTRAINT fk_shop_operating_hours_shop FOREIGN KEY (shop_id) REFERENCES shops(id) ON DELETE CASCADE,
  CONSTRAINT uq_shop_operating_hours_shop_day UNIQUE (shop_id, day_of_week),
  CONSTRAINT ck_shop_operating_hours_day CHECK (day_of_week BETWEEN 0 AND 6),
  CONSTRAINT ck_shop_operating_hours_time CHECK (
    is_closed OR (open_time IS NOT NULL AND close_time IS NOT NULL AND open_time < close_time)
  )
);

-- +goose Down
DROP TABLE shop_operating_hours;
