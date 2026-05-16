-- +goose Up
CREATE TABLE shop_categories (
  shop_id         UUID            NOT NULL,
  category_id     UUID            NOT NULL,
  created_at      TIMESTAMPTZ     NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_shop_categories_shop FOREIGN KEY (shop_id) REFERENCES shops(id) ON DELETE CASCADE,
  CONSTRAINT fk_shop_categories_category FOREIGN KEY (category_id) REFERENCES categories(id) ON DELETE CASCADE,
  CONSTRAINT pk_shop_categories PRIMARY KEY (shop_id, category_id)
);

CREATE INDEX idx_shop_categories_category_id ON shop_categories(category_id);

-- +goose Down
DROP TABLE shop_categories;
