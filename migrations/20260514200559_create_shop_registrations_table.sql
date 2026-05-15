-- +goose Up
CREATE TYPE registration_status AS ENUM ('pending', 'approved', 'rejected');

CREATE TABLE shop_registrations (
  id                UUID PRIMARY KEY DEFAULT uuidv7(),
  shop_id           UUID NOT NULL REFERENCES shops(id) ON DELETE CASCADE,
  submitted_by      UUID NOT NULL REFERENCES users(id) ON DELETE SET NULL,
  reviewed_by       UUID REFERENCES users(id) ON DELETE SET NULL,
  status            registration_status NOT NULL DEFAULT 'pending',
  rejection_reason  TEXT,
  submitted_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  reviewed_at       TIMESTAMPTZ
);

CREATE INDEX idx_shop_registrations_shop_id 
ON shop_registrations(shop_id);

CREATE INDEX idx_shop_registrations_status 
ON shop_registrations(status);

-- +goose Down
DROP TABLE shop_registrations;
DROP TYPE IF EXISTS registration_status;
