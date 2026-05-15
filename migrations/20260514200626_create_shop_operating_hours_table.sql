-- +goose Up
CREATE TABLE shop_operating_hours (
  id          UUID      PRIMARY KEY DEFAULT uuidv7(),
  shop_id     UUID      NOT NULL,
  day_of_week SMALLINT  NOT NULL,
  open_time   TIME      NOT NULL,
  close_time  TIME      NOT NULL,

  CONSTRAINT fk_shop_operating_hours_shop FOREIGN KEY (shop_id) REFERENCES shops(id) ON DELETE CASCADE,
  CONSTRAINT ck_shop_operating_hours_day CHECK (day_of_week BETWEEN 0 AND 6),
  CONSTRAINT ck_shop_operating_hours_time CHECK (open_time < close_time)
);

CREATE INDEX idx_shop_operating_hours_shop_id_day_of_week ON shop_operating_hours(shop_id, day_of_week);

-- +goose Down
DROP TABLE shop_operating_hours;
