-- +goose Up
CREATE TYPE auth_provider AS ENUM ('local', 'google');

CREATE TABLE auth_accounts (
  id                  UUID          PRIMARY KEY DEFAULT uuidv7(),
  user_id             UUID          NOT NULL,
  provider            auth_provider NOT NULL,
  provider_user_id    VARCHAR(255)  NOT NULL,
  password_hash       TEXT,
  created_at          TIMESTAMPTZ   NOT NULL DEFAULT NOW(),
  updated_at          TIMESTAMPTZ   NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_auth_accounts_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT uq_auth_accounts_user_provider UNIQUE (user_id, provider),
  CONSTRAINT uq_auth_accounts_provider_provider_user UNIQUE (provider, provider_user_id),
  CONSTRAINT ck_auth_accounts_provider_password CHECK (
    (provider = 'local'  AND password_hash IS NOT NULL) OR
    (provider <> 'local' AND password_hash IS NULL)
  )
);

CREATE TRIGGER trg_auth_accounts_set_updated_at
BEFORE UPDATE ON auth_accounts
FOR EACH ROW
EXECUTE FUNCTION update_updated_at_column();

-- +goose Down
DROP TABLE auth_accounts;
DROP TYPE IF EXISTS auth_provider;
