-- +goose Up
CREATE TABLE notifications (
  id            UUID            PRIMARY KEY DEFAULT uuidv7(),
  user_id       UUID            NOT NULL,
  type          VARCHAR(100)    NOT NULL,
  title         VARCHAR(255)    NOT NULL,
  body          TEXT            NOT NULL,
  is_read       BOOLEAN         NOT NULL DEFAULT FALSE,
  created_at    TIMESTAMPTZ     NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_notifications_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE INDEX idx_notifications_user_id ON notifications(user_id);

-- +goose Down
DROP TABLE notifications;
