-- +goose Up
CREATE TABLE technicians (
  id            UUID            PRIMARY KEY DEFAULT uuidv7(),
  shop_id       UUID            NOT NULL,
  user_id       UUID            NOT NULL,
  is_active     BOOLEAN         NOT NULL DEFAULT TRUE,
  created_at    TIMESTAMPTZ     NOT NULL DEFAULT NOW(),
  updated_at    TIMESTAMPTZ     NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_technicians_shop FOREIGN KEY (shop_id) REFERENCES shops(id) ON DELETE CASCADE,
  CONSTRAINT fk_technicians_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT uq_technicians_shop_user UNIQUE (shop_id, user_id)
);

CREATE INDEX idx_technicians_user_id ON technicians(user_id);

CREATE TRIGGER trg_technicians_set_updated_at
BEFORE UPDATE ON technicians
FOR EACH ROW
EXECUTE FUNCTION update_updated_at_column();

-- +goose Down
DROP TABLE technicians;
