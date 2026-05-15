-- +goose Up
CREATE TYPE reschedule_status AS ENUM ('pending', 'approved', 'rejected');

CREATE TABLE reschedule_requests (
  id                UUID                  PRIMARY KEY DEFAULT uuidv7(),
  booking_id        UUID                  NOT NULL,
  requested_by      UUID                  NOT NULL,
  responded_by      UUID,
  proposed_time     TIMESTAMPTZ           NOT NULL,
  reason            TEXT,
  reject_reason     TEXT,
  status            reschedule_status     NOT NULL DEFAULT 'pending',
  responded_at      TIMESTAMPTZ,
  created_at        TIMESTAMPTZ           NOT NULL DEFAULT NOW(),

  CONSTRAINT fk_reschedule_requests_booking FOREIGN KEY (booking_id) REFERENCES bookings(id) ON DELETE CASCADE,
  CONSTRAINT fk_reschedule_requests_user FOREIGN KEY (requested_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT fk_reschedule_requests_responder FOREIGN KEY (responded_by) REFERENCES users(id) ON DELETE SET NULL,
  CONSTRAINT ck_reschedule_requests_status CHECK (status IN ('pending', 'approved', 'rejected'))
);

-- +goose Down
DROP TABLE reschedule_requests;
DROP TYPE reschedule_status;
