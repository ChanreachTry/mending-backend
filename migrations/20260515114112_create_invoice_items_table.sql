-- +goose Up
CREATE TABLE invoice_items (
  id            UUID            PRIMARY KEY DEFAULT uuidv7(),
  invoice_id    UUID            NOT NULL,
  description   TEXT            NOT NULL,
  quantity      INTEGER         NOT NULL DEFAULT 1,
  unit_price    NUMERIC(10, 2)  NOT NULL DEFAULT 0,
  total_price   NUMERIC(10, 2)  NOT NULL DEFAULT 0,
  created_at    TIMESTAMPTZ     NOT NULL DEFAULT NOW(),
  updated_at    TIMESTAMPTZ     NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_invoice_items_invoice FOREIGN KEY (invoice_id) REFERENCES invoices(id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE invoice_items;
