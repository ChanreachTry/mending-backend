-- +goose Up
CREATE SEQUENCE invoices_code_seq START 1;

CREATE TABLE invoices (
  id              UUID              PRIMARY KEY DEFAULT uuidv7(),
  code            VARCHAR(20)       NOT NULL UNIQUE DEFAULT 'INV-' || TO_CHAR(NOW(), 'YYYYMMDD') || '-' || LPAD(nextval('invoices_code_seq')::text, 4, '0'),
  booking_id      UUID              NOT NULL UNIQUE,
  subtotal        NUMERIC(10, 2)    NOT NULL DEFAULT 0,
  discount        NUMERIC(10, 2)    NOT NULL DEFAULT 0,
  total           NUMERIC(10, 2)    NOT NULL DEFAULT 0,
  status          invoice_status    NOT NULL DEFAULT 'draft',
  created_at      TIMESTAMPTZ       NOT NULL DEFAULT NOW(),
  updated_at      TIMESTAMPTZ       NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_invoices_booking FOREIGN KEY (booking_id) REFERENCES bookings(id) ON DELETE CASCADE,
  CONSTRAINT ck_invoices_amounts CHECK (subtotal >= 0 AND discount >= 0 AND total >= 0)
);

CREATE TRIGGER trg_invoices_set_updated_at
BEFORE UPDATE ON invoices
FOR EACH ROW
EXECUTE FUNCTION update_updated_at_column();

-- +goose Down
DROP TABLE invoices;
DROP SEQUENCE invoices_code_seq;
