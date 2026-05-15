-- +goose Up
CREATE TYPE shop_status AS ENUM ('pending', 'approved', 'rejected');
CREATE TYPE service_mode AS ENUM ('in_store', 'on_site', 'both');

CREATE TABLE shops (
  id              UUID                    PRIMARY KEY DEFAULT uuidv7(),
  owner_id        UUID                    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name            VARCHAR(255)            NOT NULL,
  description     TEXT,
  address_line    VARCHAR(255)            NOT NULL,
  address_note    TEXT,
  province        VARCHAR(100)            NOT NULL DEFAULT 'Phnom Penh',
  location        GEOGRAPHY(POINT, 4326)  NOT NULL,
  status          shop_status             NOT NULL DEFAULT 'pending',
  service_mode    service_mode            NOT NULL,
  average_rating  DECIMAL(3, 2)           DEFAULT 0 CHECK (average_rating >= 0 AND average_rating <= 5),
  review_count    INTEGER                 DEFAULT 0,
  created_at      TIMESTAMPTZ             NOT NULL DEFAULT NOW(),
  updated_at      TIMESTAMPTZ             NOT NULL DEFAULT NOW(),
);

CREATE INDEX idx_shops_owner_id 
ON shops(owner_id);

CREATE INDEX idx_shops_location 
ON shops USING GIST(location);

CREATE INDEX idx_shops_status 
ON shops(status);

CREATE TRIGGER trg_shops_set_updated_at
BEFORE UPDATE ON shops
FOR EACH ROW
EXECUTE FUNCTION update_updated_at_column();

-- +goose Down
DROP TABLE shops;
DROP TYPE IF EXISTS shop_status;
DROP TYPE IF EXISTS service_mode;
