-- +goose Up
CREATE TABLE shop_contacts (
  id              UUID            PRIMARY KEY DEFAULT uuidv7(),
  shop_id         UUID            NOT NULL,
  type            contact_type    NOT NULL,
  label           VARCHAR(50),
  value           VARCHAR(500)    NOT NULL,
  sort_order      INTEGER         NOT NULL DEFAULT 1,

  CONSTRAINT fk_shop_contacts_shop FOREIGN KEY (shop_id) REFERENCES shops(id) ON DELETE CASCADE,
  CONSTRAINT uq_shop_contacts_shop_value UNIQUE (shop_id, value),
  CONSTRAINT ck_shop_contacts_sort_order CHECK (sort_order >= 1)
);

-- +goose Down
DROP TABLE shop_contacts;
