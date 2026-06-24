-- +goose Up
CREATE TABLE categories (
  id      UUID            PRIMARY KEY DEFAULT uuidv7(),
  name    VARCHAR(100)    NOT NULL UNIQUE
);

INSERT INTO categories (name)
VALUES
  ('air conditioning'),
  ('electronics'),
  ('plumbing'),
  ('vehicle')
ON CONFLICT (name) DO NOTHING;

-- +goose Down
DROP TABLE categories;
