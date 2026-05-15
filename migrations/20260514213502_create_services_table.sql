-- +goose Up
CREATE TYPE pricing_mode AS ENUM ('fixed', 'range');
CREATE TYPE service_type AS ENUM ('standard', 'diagnostic');
CREATE TYPE service_mode AS ENUM ('in_store', 'on_site');

CREATE TABLE services (
  id                  UUID            PRIMARY KEY DEFAULT uuidv7(),
  shop_id             UUID            NOT NULL,
  category_id         UUID            NOT NULL,
  name                VARCHAR(255)    NOT NULL,
  description         TEXT,
  pricing_mode        pricing_mode    NOT NULL,
  min_price           NUMERIC(10, 2)  NOT NULL,
  max_price           NUMERIC(10, 2),
  service_type        service_type    NOT NULL,
  service_mode        service_mode    NOT NULL,
  estimated_duration  INTEGER         NOT NULL, -- in minutes
  created_at          TIMESTAMPTZ     NOT NULL DEFAULT NOW(),
  updated_at          TIMESTAMPTZ     NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_services_shop FOREIGN KEY (shop_id) REFERENCES shops(id) ON DELETE CASCADE,
  CONSTRAINT fk_services_category FOREIGN KEY (category_id) REFERENCES service_categories(id) ON DELETE SET NULL,
  CONSTRAINT ck_services_price CHECK (
    (min_price >= 0) AND
    (pricing_mode = 'fixed' AND max_price IS NULL) OR
    (pricing_mode = 'range' AND max_price IS NOT NULL AND max_price > min_price)
  )
);

CREATE INDEX idx_services_shop_id ON services(shop_id);
CREATE INDEX idx_services_category_id ON services(category_id);

-- +goose Down
DROP TABLE services;
DROP TYPE IF EXISTS pricing_mode;
DROP TYPE IF EXISTS service_type;
DROP TYPE IF EXISTS service_mode;
