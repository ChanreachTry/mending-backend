-- +goose Up
CREATE TABLE sessions (
  id            UUID            PRIMARY KEY DEFAULT uuidv7(),
  user_id       UUID            NOT NULL,
  token_hash    TEXT            NOT NULL UNIQUE,
  expires_at    TIMESTAMPTZ     NOT NULL,
  created_at    TIMESTAMPTZ     NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_sessions_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE INDEX idx_sessions_user_id ON sessions(user_id);
CREATE INDEX idx_sessions_expires_at ON sessions(expires_at);

-- +goose Down
DROP TABLE sessions;
