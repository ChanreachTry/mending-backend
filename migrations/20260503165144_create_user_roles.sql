-- +goose Up
CREATE TABLE user_roles (
  user_id			UUID				NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  role_id			UUID				NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
  created_at	TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  
  PRIMARY KEY (user_id, role_id)
);

-- +goose Down
DROP TABLE user_roles;
