-- +goose Up
CREATE TABLE notifications (
  id            UUID            PRIMARY KEY DEFAULT uuidv7(),
  user_id       UUID            NOT NULL,
  role          VARCHAR(20)     NOT NULL,
  type          VARCHAR(100)    NOT NULL,
  title         VARCHAR(255)    NOT NULL,
  body          TEXT            NOT NULL,
  metadata      JSONB,
  read_at       TIMESTAMPTZ,
  created_at    TIMESTAMPTZ     NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_notifications_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE INDEX idx_notifications_user_id ON notifications(user_id);
CREATE INDEX idx_notifications_unread ON notifications(user_id) WHERE read_at IS NULL;
CREATE INDEX idx_notifications_user_role ON notifications(user_id, role);

-- +goose Down
DROP TABLE notifications;
