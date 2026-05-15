-- +goose Up
CREATE TABLE shop_categories (
  shop_id     UUID        NOT NULL REFERENCES shops(id) ON DELETE CASCADE,
  category_id UUID        NOT NULL REFERENCES categories(id) ON DELETE CASCADE,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),

  PRIMARY KEY (shop_id, category_id)
);

CREATE INDEX idx_shop_categories_category_id 
ON shop_categories(category_id);

-- +goose Down
DROP TABLE shop_categories;
