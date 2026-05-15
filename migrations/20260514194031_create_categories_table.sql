-- +goose Up
CREATE TABLE categories (
  id    UUID          PRIMARY KEY DEFAULT uuidv7(),
  name  VARCHAR(100)  NOT NULL UNIQUE
);

-- +goose Down
DROP TABLE categories;
