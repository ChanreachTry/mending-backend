-- +goose Up
CREATE TABLE users (
  id                      UUID            PRIMARY KEY DEFAULT uuidv7(),
  full_name               VARCHAR(100)    NOT NULL,
  username                VARCHAR(50)     NOT NULL UNIQUE,
  email                   VARCHAR(255)    NOT NULL UNIQUE,
  phone_number            VARCHAR(20),
  profile_image_url       TEXT,
  is_email_verified       BOOLEAN         NOT NULL DEFAULT FALSE,
  is_profile_complete     BOOLEAN         NOT NULL DEFAULT FALSE,
  created_at              TIMESTAMPTZ     NOT NULL DEFAULT NOW(),
  updated_at              TIMESTAMPTZ     NOT NULL DEFAULT NOW()
);

CREATE TRIGGER trg_users_set_updated_at
BEFORE UPDATE ON users
FOR EACH ROW
EXECUTE FUNCTION update_updated_at_column();

-- +goose Down
DROP TABLE users;
