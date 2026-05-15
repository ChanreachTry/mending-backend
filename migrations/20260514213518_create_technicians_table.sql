-- +goose Up
CREATE TABLE technicians (
  id            UUID          PRIMARY KEY DEFAULT uuidv7(),
  shop_id       UUID          NOT NULL,
  user_id       UUID          NOT NULL,
  created_at    TIMESTAMPTZ   NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_technicians_shop FOREIGN KEY (shop_id) REFERENCES shops(id) ON DELETE CASCADE,
  CONSTRAINT fk_technicians_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT uq_technicians_shop_user UNIQUE (shop_id, user_id)
);

-- +goose Down
DROP TABLE technicians;
