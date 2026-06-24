-- +goose Up
CREATE TABLE shops (
  id                  UUID                      PRIMARY KEY DEFAULT uuidv7(),
  owner_id            UUID                      NOT NULL,
  name                VARCHAR(255)              NOT NULL,
  description         TEXT                      NOT NULL,
  profile_image_url   TEXT                      NOT NULL,
  cover_image_url     TEXT                      NOT NULL,
  address_line        TEXT                      NOT NULL,
  location            GEOGRAPHY(POINT, 4326)    NOT NULL,
  status              shop_status               NOT NULL DEFAULT 'pending',
  service_mode        service_mode              NOT NULL,
  average_rating      DECIMAL(3, 2)             NOT NULL DEFAULT 0,
  review_count        INTEGER                   NOT NULL DEFAULT 0,
  created_at          TIMESTAMPTZ               NOT NULL DEFAULT NOW(),
  updated_at          TIMESTAMPTZ               NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_shops_owner FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT uq_shops_owner UNIQUE (owner_id),
  CONSTRAINT ck_shops_average_rating CHECK (average_rating >= 0 AND average_rating <= 5),
  CONSTRAINT ck_shops_review_count CHECK (review_count >= 0)
);

CREATE INDEX idx_shops_location ON shops USING GIST(location);
CREATE INDEX idx_shops_status ON shops(status);

CREATE TRIGGER trg_shops_set_updated_at
BEFORE UPDATE ON shops
FOR EACH ROW
EXECUTE FUNCTION update_updated_at_column();

-- +goose Down
DROP TABLE shops;
