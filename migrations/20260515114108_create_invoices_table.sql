-- +goose Up
CREATE TYPE invoice_status AS ENUM ('draft', 'finalized');

CREATE TABLE invoices (
  id              UUID            PRIMARY KEY DEFAULT uuidv7(),
  booking_id      UUID            NOT NULL,
  subtotal        NUMERIC(10, 2)  NOT NULL DEFAULT 0,
  discount        NUMERIC(10, 2)  NOT NULL DEFAULT 0,
  total           NUMERIC(10, 2)  NOT NULL DEFAULT 0,
  status          invoice_status  NOT NULL DEFAULT 'draft',
  created_at      TIMESTAMPTZ     NOT NULL DEFAULT NOW(),
  updated_at      TIMESTAMPTZ     NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_invoices_booking FOREIGN KEY (booking_id) REFERENCES bookings(id) ON DELETE CASCADE,
  CONSTRAINT ck_invoices_status CHECK (status IN ('draft', 'finalized'))
);

-- +goose Down
DROP TABLE invoices;
DROP TYPE invoice_status;
