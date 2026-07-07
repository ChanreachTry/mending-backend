-- +goose Up
CREATE TABLE invoice_items (
  id                    UUID              PRIMARY KEY DEFAULT uuidv7(),
  invoice_id            UUID              NOT NULL,
  name                  VARCHAR(255)      NOT NULL,
  quantity              INTEGER           NOT NULL DEFAULT 1,
  unit_price            NUMERIC(10, 2)    NOT NULL DEFAULT 0,
  sort_order            INTEGER           NOT NULL DEFAULT 1,
  booking_service_id    UUID,
  created_at            TIMESTAMPTZ       NOT NULL DEFAULT NOW(),
  updated_at            TIMESTAMPTZ       NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_invoice_items_invoice FOREIGN KEY (invoice_id) REFERENCES invoices(id) ON DELETE CASCADE,
  CONSTRAINT fk_invoice_items_booking_service FOREIGN KEY (booking_service_id) REFERENCES booking_services(id) ON DELETE SET NULL,
  CONSTRAINT ck_invoice_items_quantity CHECK (quantity > 0),
  CONSTRAINT ck_invoice_items_unit_price CHECK (unit_price >= -1),
  CONSTRAINT ck_invoice_items_sort_order CHECK (sort_order >= 1)
);

CREATE INDEX idx_invoice_items_invoice_id ON invoice_items(invoice_id);
CREATE INDEX idx_invoice_items_booking_service_id ON invoice_items(booking_service_id);

CREATE TRIGGER trg_invoice_items_set_updated_at
BEFORE UPDATE ON invoice_items
FOR EACH ROW
EXECUTE FUNCTION update_updated_at_column();

-- +goose Down
DROP TABLE invoice_items;
