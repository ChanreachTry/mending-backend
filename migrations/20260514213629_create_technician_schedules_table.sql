-- +goose Up
CREATE TABLE technician_schedules (
  id                UUID          PRIMARY KEY DEFAULT uuidv7(),
  technician_id     UUID          NOT NULL,
  day_of_week       SMALLINT      NOT NULL,
  start_time        TIME          NOT NULL,
  end_time          TIME          NOT NULL,

  CONSTRAINT fk_technician_schedules_technician FOREIGN KEY (technician_id) REFERENCES technicians(id) ON DELETE CASCADE,
  CONSTRAINT uq_technician_schedules_technician_day UNIQUE (technician_id, day_of_week),
  CONSTRAINT ck_technician_schedules_day CHECK (day_of_week BETWEEN 0 AND 6),
  CONSTRAINT ck_technician_schedules_time CHECK (start_time < end_time)
);

-- +goose Down
DROP TABLE technician_schedules;
