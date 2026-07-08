-- name: IsTechnicianActiveByUserID :one
SELECT is_active FROM technicians
WHERE user_id = @user_id;

-- Used to render the correct set of service-mode sections (on-site/in-store)
-- on the technician's task list even when they have zero assigned tasks.
-- name: GetTechnicianShopServiceMode :one
SELECT s.service_mode::text AS service_mode
FROM technicians t
JOIN shops s ON s.id = t.shop_id
WHERE t.user_id = @user_id;

-- name: CreateTechnicianRecord :one
INSERT INTO technicians (shop_id, user_id)
VALUES (@shop_id, @user_id)
RETURNING id, created_at;

-- name: CreateTechnicianSchedule :exec
INSERT INTO technician_schedules (technician_id, day_of_week, is_off, start_time, end_time)
VALUES (@technician_id, @day_of_week, @is_off, @start_time, @end_time);

-- name: GetTechnicianByID :one
SELECT
  t.id,
  t.user_id,
  u.full_name,
  u.username,
  COALESCE(u.email, '')::text AS email,
  u.is_email_verified,
  u.phone_number,
  u.profile_image_url,
  t.is_active,
  t.created_at
FROM technicians t
JOIN users u ON u.id = t.user_id
WHERE t.id = @id AND t.shop_id = @shop_id;

-- name: ListTechnicianSchedule :many
SELECT id, day_of_week, is_off, start_time, end_time
FROM technician_schedules
WHERE technician_id = @technician_id
ORDER BY day_of_week;

-- name: ListShopTechnicians :many
SELECT
  t.id,
  t.user_id,
  u.full_name,
  u.username,
  COALESCE(u.email, '')::text AS email,
  u.is_email_verified,
  u.phone_number,
  u.profile_image_url,
  t.is_active,
  t.created_at,
  EXISTS (
      SELECT 1 FROM booking_assignments ba
      JOIN bookings b ON b.id = ba.booking_id
      WHERE ba.technician_id = t.id
        AND b.status IN ('assigned', 'on_the_way', 'arrived', 'checking', 'repairing')
        AND NOW() >= b.scheduled_time
        AND NOW() < b.scheduled_time + (b.total_estimated_duration || ' minutes')::interval
  ) AS is_busy
FROM technicians t
JOIN users u ON u.id = t.user_id
WHERE t.shop_id = @shop_id AND t.is_active = TRUE
ORDER BY t.created_at DESC;

-- name: ListShopTechnicianActiveTasks :many
SELECT
  ba.technician_id,
  b.id AS booking_id,
  b.status,
  b.scheduled_time,
  b.total_estimated_duration
FROM booking_assignments ba
JOIN bookings b ON b.id = ba.booking_id
JOIN technicians t ON t.id = ba.technician_id
WHERE t.shop_id = @shop_id
  AND t.is_active = TRUE
  AND b.status IN ('assigned', 'on_the_way', 'arrived', 'checking', 'repairing')
ORDER BY ba.technician_id, b.scheduled_time;

-- name: ListShopTechnicianSchedules :many
SELECT ts.technician_id, ts.id, ts.day_of_week, ts.is_off, ts.start_time, ts.end_time
FROM technician_schedules ts
JOIN technicians t ON t.id = ts.technician_id
WHERE t.shop_id = @shop_id AND t.is_active = TRUE
ORDER BY ts.technician_id, ts.day_of_week;

-- name: GetActiveTechnicianUserID :one
SELECT user_id FROM technicians
WHERE id = @id AND shop_id = @shop_id AND is_active = TRUE;

-- GetTechnicianUserID is unscoped by shop/active status — used to resolve a
-- notification recipient for a technician_id already trusted from
-- booking_assignments (e.g. the previous assignee on a reassignment), who
-- may since have been deactivated but should still be notified.
-- name: GetTechnicianUserID :one
SELECT user_id FROM technicians WHERE id = @id;

-- name: ClearTechnicianSchedule :exec
DELETE FROM technician_schedules WHERE technician_id = @technician_id;

-- name: DeactivateTechnician :one
UPDATE technicians SET is_active = FALSE
WHERE id = @id AND shop_id = @shop_id AND is_active = TRUE
RETURNING user_id;
