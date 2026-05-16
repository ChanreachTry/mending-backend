-- +goose Up
CREATE TABLE roles (
  id      UUID            PRIMARY KEY DEFAULT uuidv7(),
  name    VARCHAR(50)     NOT NULL UNIQUE
);

INSERT INTO roles (name)
VALUES
  ('admin'),
  ('customer'),
  ('shop_owner'),
  ('technician')
ON CONFLICT (name) DO NOTHING;

-- +goose Down
DROP TABLE roles;
