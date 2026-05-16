-- +goose Up
CREATE TABLE user_roles (
  user_id			  UUID				    NOT NULL,
  role_id			  UUID				    NOT NULL,
  created_at		TIMESTAMPTZ     NOT NULL DEFAULT NOW(),
  
  CONSTRAINT fk_user_roles_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT fk_user_roles_role FOREIGN KEY (role_id) REFERENCES roles(id) ON DELETE CASCADE,
  CONSTRAINT pk_user_roles PRIMARY KEY (user_id, role_id)
);

CREATE INDEX idx_user_roles_role_id ON user_roles(role_id);

-- +goose Down
DROP TABLE user_roles;
