-- +goose Up
CREATE TABLE reschedule_requests (
  id                  UUID                  PRIMARY KEY DEFAULT uuidv7(),
  booking_id          UUID                  NOT NULL,
  requester_id        UUID                  NOT NULL,
  responder_id        UUID,
  proposed_time       TIMESTAMPTZ           NOT NULL,
  reason              TEXT,
  status              reschedule_status     NOT NULL DEFAULT 'pending',
  rejection_reason    TEXT,
  requested_at        TIMESTAMPTZ           NOT NULL DEFAULT NOW(),
  responded_at        TIMESTAMPTZ,

  CONSTRAINT fk_reschedule_requests_booking FOREIGN KEY (booking_id) REFERENCES bookings(id) ON DELETE CASCADE,
  CONSTRAINT fk_reschedule_requests_requester FOREIGN KEY (requester_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT fk_reschedule_requests_responder FOREIGN KEY (responder_id) REFERENCES users(id) ON DELETE SET NULL
);

CREATE INDEX idx_reschedule_requests_booking_id ON reschedule_requests(booking_id);
CREATE INDEX idx_reschedule_requests_requester_id ON reschedule_requests(requester_id);
CREATE INDEX idx_reschedule_requests_status ON reschedule_requests(status);

-- +goose Down
DROP TABLE reschedule_requests;
