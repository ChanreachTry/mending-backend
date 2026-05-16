-- +goose Up
CREATE TABLE shop_registrations (
  id                  UUID                    PRIMARY KEY DEFAULT uuidv7(),
  shop_id             UUID                    NOT NULL,
  submitter_id        UUID                    NOT NULL,
  reviewer_id         UUID,
  status              registration_status     NOT NULL DEFAULT 'pending',
  rejection_reason    TEXT,
  submitted_at        TIMESTAMPTZ             NOT NULL DEFAULT NOW(),
  reviewed_at         TIMESTAMPTZ,

  CONSTRAINT fk_shop_registrations_shop FOREIGN KEY (shop_id) REFERENCES shops(id) ON DELETE CASCADE,
  CONSTRAINT fk_shop_registrations_submitter FOREIGN KEY (submitter_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT fk_shop_registrations_reviewer FOREIGN KEY (reviewer_id) REFERENCES users(id) ON DELETE SET NULL
);

CREATE INDEX idx_shop_registrations_shop_id ON shop_registrations(shop_id);
CREATE INDEX idx_shop_registrations_status ON shop_registrations(status);

-- +goose Down
DROP TABLE shop_registrations;
