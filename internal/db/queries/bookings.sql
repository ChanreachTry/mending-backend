-- ---- shop/user lookups used only by the booking package ----

-- name: GetShopOwnerUserID :one
SELECT owner_id FROM shops WHERE id = @shop_id;

-- name: GetShopOwnerAndStatusForBooking :one
SELECT owner_id, status::text AS status FROM shops WHERE id = @shop_id;

-- name: ShopHasActiveTechnician :one
SELECT EXISTS(SELECT 1 FROM technicians WHERE shop_id = @shop_id AND is_active = true);

-- name: GetShopOwnerEmail :one
SELECT COALESCE(u.email, '') AS email, u.full_name
FROM shops s
JOIN users u ON u.id = s.owner_id
WHERE s.id = @shop_id;

-- name: GetUserFullName :one
SELECT full_name FROM users WHERE id = @id;

-- ---- availability ----

-- name: GetShopOperatingHoursForDay :one
SELECT COALESCE(open_time, '00:00'::time) AS open_time,
       COALESCE(close_time, '00:00'::time) AS close_time,
       is_closed
FROM shop_operating_hours
WHERE shop_id = @shop_id AND day_of_week = @day_of_week;

-- name: ListActiveTechnicianSchedulesForDay :many
SELECT t.id AS technician_id, ts.start_time, ts.end_time
FROM technicians t
JOIN technician_schedules ts ON ts.technician_id = t.id
WHERE t.shop_id = @shop_id
  AND t.is_active = true
  AND ts.day_of_week = @day_of_week
  AND ts.is_off = false
ORDER BY t.id;

-- name: ListShopBusyWindows :many
-- exclude_booking_id (pass the zero UUID for none) lets a reschedule flow
-- exclude that booking's own current assignment from the conflict check.
SELECT ba.technician_id,
       b.scheduled_time AS busy_from,
       (b.scheduled_time + (b.total_estimated_duration * INTERVAL '1 minute'))::timestamptz AS busy_to
FROM booking_assignments ba
JOIN bookings b ON b.id = ba.booking_id
JOIN technicians t ON t.id = ba.technician_id
WHERE t.shop_id = @shop_id
  AND b.id != @exclude_booking_id
  AND b.status IN ('confirmed', 'assigned', 'on_the_way', 'arrived', 'checking', 'repairing')
  AND b.scheduled_time < @date_end
  AND b.scheduled_time + (b.total_estimated_duration * INTERVAL '1 minute') > @date_start;

-- name: CheckShopSlotAvailable :one
-- scheduled_time/end_time are the candidate booking's start/end, precomputed
-- by the caller (avoids repeating duration arithmetic across the query, which
-- also works around an sqlc named-parameter rewriter bug with repeated casts).
-- end_time_of_day duplicates end_time's value under its own name so sqlc
-- doesn't have to infer one Go type for two different casts of the same param.
-- exclude_booking_id (pass the zero UUID for none) lets a reschedule flow
-- exclude that booking's own current assignment from the conflict check.
SELECT EXISTS(
    SELECT 1
    FROM technicians t
    JOIN technician_schedules ts ON ts.technician_id = t.id
    WHERE t.shop_id = @shop_id
      AND t.is_active = true
      AND ts.day_of_week = EXTRACT(DOW FROM @scheduled_time::timestamptz)::smallint
      AND ts.start_time <= @scheduled_time::time
      AND ts.end_time >= sqlc.arg(end_time_of_day)::timestamptz::time
      AND NOT EXISTS (
        SELECT 1
        FROM booking_assignments ba
        JOIN bookings b ON b.id = ba.booking_id
        WHERE ba.technician_id = t.id
          AND b.shop_id = @shop_id
          AND b.id != @exclude_booking_id
          AND b.status IN ('confirmed', 'assigned', 'on_the_way', 'arrived', 'checking', 'repairing')
          AND b.scheduled_time < @end_time::timestamptz
          AND b.scheduled_time + (b.total_estimated_duration * INTERVAL '1 minute') > @scheduled_time::timestamptz
      )
) AS available;

-- name: CheckTechnicianAvailable :one
SELECT EXISTS(
    SELECT 1
    FROM technicians t
    JOIN technician_schedules ts ON ts.technician_id = t.id
    WHERE t.id = @technician_id
      AND t.is_active = true
      AND ts.day_of_week = EXTRACT(DOW FROM @scheduled_time::timestamptz)::smallint
      AND ts.start_time <= @scheduled_time::time
      AND ts.end_time >= sqlc.arg(end_time_of_day)::timestamptz::time
      AND NOT EXISTS (
        SELECT 1
        FROM booking_assignments ba
        JOIN bookings b ON b.id = ba.booking_id
        WHERE ba.technician_id = t.id
          AND b.id != @exclude_booking_id
          AND b.status IN ('confirmed', 'assigned', 'on_the_way', 'arrived', 'checking', 'repairing')
          AND b.scheduled_time < @end_time::timestamptz
          AND b.scheduled_time + (b.total_estimated_duration * INTERVAL '1 minute') > @scheduled_time::timestamptz
      )
) AS available;

-- ---- services ----

-- name: ListServicesByIDsForShop :many
SELECT id, name, pricing_mode::text, min_price::text,
       COALESCE(max_price::text, '')::text AS max_price, service_type::text,
       service_mode::text, estimated_duration
FROM services
WHERE id = ANY(@ids::uuid[]) AND shop_id = @shop_id;

-- ---- booking create ----

-- name: AcquireBookingCreationLock :exec
-- Serializes concurrent create-booking attempts that share the same
-- customer+shop+scheduled_time (e.g. a double-click or a client retry),
-- released automatically at transaction end.
SELECT pg_advisory_xact_lock(hashtextextended(@lock_key::text, 0));

-- name: CheckDuplicateBookingRequest :one
-- True if this customer already has another active booking of the same type
-- at this shop+time. This prevents late client retries from creating
-- duplicates after a slow image upload succeeds but the browser misses the
-- response, and (via exclude_booking_id) also guards the no-approval-needed
-- direct-reschedule path against landing on another of the customer's own
-- active bookings.
SELECT EXISTS(
    SELECT 1 FROM bookings
    WHERE customer_id = @customer_id
      AND shop_id = @shop_id
      AND scheduled_time = @scheduled_time
      AND type = @type::booking_type
      AND id != @exclude_booking_id
      AND status NOT IN ('rejected', 'cancelled', 'completed')
) AS duplicate;

-- name: CountPendingCustomerBookingsAtShop :one
-- Used to cap how many unconfirmed (pending) booking requests one customer
-- may have open at a single shop at once.
SELECT COUNT(*)::int FROM bookings
WHERE customer_id = @customer_id AND shop_id = @shop_id AND status = 'pending';

-- name: InsertOnSiteBooking :one
INSERT INTO bookings
    (code, customer_id, shop_id, type, scheduled_time, total_estimated_duration,
     address_line, location, phone_number, customer_note)
VALUES (@code, @customer_id, @shop_id, @type::booking_type, @scheduled_time, @total_estimated_duration, @address_line,
        ST_SetSRID(ST_MakePoint(@longitude::float8, @latitude::float8), 4326), @phone_number,
        NULLIF(@customer_note::text, ''))
RETURNING id;

-- name: InsertInStoreBooking :one
INSERT INTO bookings
    (code, customer_id, shop_id, type, scheduled_time, total_estimated_duration, phone_number, customer_note)
VALUES (@code, @customer_id, @shop_id, @type::booking_type, @scheduled_time, @total_estimated_duration, @phone_number,
        NULLIF(@customer_note::text, ''))
RETURNING id;

-- name: InsertBookingService :exec
INSERT INTO booking_services
    (booking_id, service_id, service_name, pricing_mode, min_price, max_price,
     service_type, quantity, estimated_duration)
VALUES (@booking_id, @service_id, @service_name, @pricing_mode::pricing_mode, sqlc.arg(min_price)::text::numeric,
        NULLIF(sqlc.arg(max_price)::text, '')::numeric,
        @service_type::service_type, @quantity, @estimated_duration);

-- name: InsertBookingImage :exec
INSERT INTO booking_images (booking_id, image_url) VALUES (@booking_id, @image_url);

-- ---- booking detail fetch ----

-- name: GetBookingDetailForCustomer :one
SELECT b.id, b.code, b.shop_id, s.name AS shop_name,
       COALESCE(s.profile_image_url, '') AS shop_profile_image_url,
       b.customer_id, u.full_name AS customer_name,
       COALESCE(u.profile_image_url, '') AS customer_profile_image_url,
       b.type::text, b.status::text,
       b.scheduled_time, b.total_estimated_duration,
       COALESCE(b.address_line, '') AS address_line,
       COALESCE(ST_X(b.location::geometry), 0)::float8 AS longitude,
       COALESCE(ST_Y(b.location::geometry), 0)::float8 AS latitude,
       b.phone_number,
       COALESCE(b.customer_note, '') AS customer_note,
       COALESCE(b.cancellation_reason, '') AS cancellation_reason,
       COALESCE(b.rejection_reason, '') AS rejection_reason,
       b.created_at, b.updated_at
FROM bookings b
JOIN shops s ON s.id = b.shop_id
JOIN users u ON u.id = b.customer_id
WHERE b.id = @booking_id AND b.customer_id = @customer_id;

-- name: GetBookingDetailForShop :one
SELECT b.id, b.code, b.shop_id, s.name AS shop_name,
       COALESCE(s.profile_image_url, '') AS shop_profile_image_url,
       b.customer_id, u.full_name AS customer_name,
       COALESCE(u.profile_image_url, '') AS customer_profile_image_url,
       b.type::text, b.status::text,
       b.scheduled_time, b.total_estimated_duration,
       COALESCE(b.address_line, '') AS address_line,
       COALESCE(ST_X(b.location::geometry), 0)::float8 AS longitude,
       COALESCE(ST_Y(b.location::geometry), 0)::float8 AS latitude,
       b.phone_number,
       COALESCE(b.customer_note, '') AS customer_note,
       COALESCE(b.cancellation_reason, '') AS cancellation_reason,
       COALESCE(b.rejection_reason, '') AS rejection_reason,
       b.created_at, b.updated_at
FROM bookings b
JOIN shops s ON s.id = b.shop_id
JOIN users u ON u.id = b.customer_id
WHERE b.id = @booking_id AND b.shop_id = @shop_id;

-- GetBookingDetailByID is unscoped by caller (no customer/shop filter) —
-- only for internal use building notification/email content after an
-- action has already been authorized, never exposed directly to a handler.
-- name: GetBookingDetailByID :one
SELECT b.id, b.code, b.shop_id, s.name AS shop_name,
       COALESCE(s.profile_image_url, '') AS shop_profile_image_url,
       b.customer_id, u.full_name AS customer_name,
       COALESCE(u.profile_image_url, '') AS customer_profile_image_url,
       b.type::text, b.status::text,
       b.scheduled_time, b.total_estimated_duration,
       COALESCE(b.address_line, '') AS address_line,
       COALESCE(ST_X(b.location::geometry), 0)::float8 AS longitude,
       COALESCE(ST_Y(b.location::geometry), 0)::float8 AS latitude,
       b.phone_number,
       COALESCE(b.customer_note, '') AS customer_note,
       COALESCE(b.cancellation_reason, '') AS cancellation_reason,
       COALESCE(b.rejection_reason, '') AS rejection_reason,
       b.created_at, b.updated_at
FROM bookings b
JOIN shops s ON s.id = b.shop_id
JOIN users u ON u.id = b.customer_id
WHERE b.id = @booking_id;

-- name: ListBookingImages :many
SELECT image_url FROM booking_images WHERE booking_id = @booking_id ORDER BY uploaded_at;

-- name: ListBookingServiceLines :many
SELECT bs.id, bs.service_id, bs.service_name,
       bs.pricing_mode::text, bs.min_price::text, COALESCE(bs.max_price::text, '')::text AS max_price,
       bs.service_type::text, bs.quantity, bs.estimated_duration, bs.status::text
FROM booking_services bs
WHERE bs.booking_id = @booking_id
ORDER BY bs.added_at;

-- ---- list bookings ----

-- name: ListCustomerBookings :many
SELECT b.id, b.code, b.shop_id, s.name AS shop_name,
       COALESCE(s.profile_image_url, '') AS shop_profile_image_url,
       b.customer_id, u.full_name AS customer_name,
       COALESCE(u.profile_image_url, '') AS customer_profile_image_url,
       b.type::text, b.status::text,
       b.scheduled_time, b.total_estimated_duration, b.created_at, b.updated_at,
       ARRAY(
           SELECT bs.service_name
           FROM booking_services bs
           WHERE bs.booking_id = b.id
           ORDER BY bs.added_at
       )::text[] AS service_names,
       ARRAY(
           SELECT u2.full_name
           FROM booking_assignments ba
           JOIN technicians t ON t.id = ba.technician_id
           JOIN users u2 ON u2.id = t.user_id
           WHERE ba.booking_id = b.id
           ORDER BY ba.assigned_at
       )::text[] AS technician_names,
       COUNT(*) OVER()::bigint AS total_count
FROM bookings b
JOIN shops s ON s.id = b.shop_id
JOIN users u ON u.id = b.customer_id
WHERE b.customer_id = @customer_id
  AND (
    @status::text = ''
    OR (@status::text = 'active' AND b.status NOT IN ('completed', 'cancelled', 'rejected'))
    OR (@status::text = 'pending' AND b.status = 'pending')
    OR (@status::text = 'incoming' AND b.status IN ('confirmed', 'assigned'))
    OR (@status::text = 'ongoing' AND b.status IN ('on_the_way', 'arrived', 'checking', 'repairing'))
    OR (@status::text = 'history' AND b.status IN ('completed', 'cancelled', 'rejected'))
    OR b.status::text = @status::text
  )
  AND (@search::text = '' OR s.name ILIKE '%' || @search || '%' OR b.code ILIKE '%' || @search || '%'
       OR TO_CHAR(b.scheduled_time AT TIME ZONE 'Asia/Phnom_Penh', 'YYYY-MM-DD') ILIKE '%' || @search || '%'
       OR TO_CHAR(b.scheduled_time AT TIME ZONE 'Asia/Phnom_Penh', 'FMDay, FMMonth FMDD, YYYY') ILIKE '%' || @search || '%')
ORDER BY b.scheduled_time DESC
OFFSET @page_offset LIMIT @page_limit;

-- name: ListShopBookings :many
SELECT b.id, b.code, b.shop_id, s.name AS shop_name,
       COALESCE(s.profile_image_url, '') AS shop_profile_image_url,
       b.customer_id, u.full_name AS customer_name,
       COALESCE(u.profile_image_url, '') AS customer_profile_image_url,
       b.type::text, b.status::text,
       b.scheduled_time, b.total_estimated_duration, b.created_at, b.updated_at,
       b.phone_number,
       ARRAY(
           SELECT bs.service_name
           FROM booking_services bs
           WHERE bs.booking_id = b.id
           ORDER BY bs.added_at
       )::text[] AS service_names,
       COALESCE(b.address_line, '') AS address_line,
       COALESCE(s.address_line, '') AS shop_address_line,
       COALESCE(
           (SELECT SUM(bs.min_price::numeric * bs.quantity)
            FROM booking_services bs
            WHERE bs.booking_id = b.id),
           0
       )::float8 AS estimated_min_total,
       COALESCE(
           (SELECT SUM(COALESCE(bs.max_price::numeric, bs.min_price::numeric) * bs.quantity)
            FROM booking_services bs
            WHERE bs.booking_id = b.id),
           0
       )::float8 AS estimated_max_total,
       COALESCE(inv.total, -1)::float8 AS invoice_total,
       COALESCE(tech.full_name, '') AS technician_name,
       COALESCE(tech_all.full_names, ARRAY[]::text[]) AS technician_names,
       COALESCE(actual.actual_duration_minutes, -1)::int AS actual_duration_minutes,
       COUNT(*) OVER()::bigint AS total_count
FROM bookings b
JOIN shops s ON s.id = b.shop_id
JOIN users u ON u.id = b.customer_id
LEFT JOIN LATERAL (
    SELECT i.total FROM invoices i
    WHERE i.booking_id = b.id AND i.status = 'finalized'
    LIMIT 1
) inv ON true
LEFT JOIN LATERAL (
    SELECT u2.full_name
    FROM booking_assignments ba
    JOIN technicians t ON t.id = ba.technician_id
    JOIN users u2 ON u2.id = t.user_id
    WHERE ba.booking_id = b.id
    ORDER BY ba.assigned_at DESC
    LIMIT 1
) tech ON true
LEFT JOIN LATERAL (
    SELECT ARRAY(
        SELECT u2.full_name
        FROM booking_assignments ba
        JOIN technicians t ON t.id = ba.technician_id
        JOIN users u2 ON u2.id = t.user_id
        WHERE ba.booking_id = b.id
        ORDER BY ba.assigned_at DESC
    )::text[] AS full_names
) tech_all ON true
LEFT JOIN LATERAL (
    SELECT ROUND(
        EXTRACT(EPOCH FROM (
            MIN(bsl.created_at) FILTER (WHERE bsl.status = 'completed') -
            COALESCE(
                MIN(bsl.created_at) FILTER (WHERE bsl.status = 'checking'),
                MIN(bsl.created_at) FILTER (WHERE bsl.status = 'repairing')
            )
        )) / 60
    )::int AS actual_duration_minutes
    FROM booking_status_logs bsl
    WHERE bsl.booking_id = b.id
) actual ON true
WHERE b.shop_id = @shop_id
  AND (@status::text = '' OR b.status::text = @status::text)
ORDER BY b.scheduled_time DESC
OFFSET @page_offset LIMIT @page_limit;

-- ---- booking party / status transitions ----

-- name: GetBookingParties :one
SELECT b.customer_id, b.shop_id, s.owner_id AS owner_user_id, b.status::text, b.type::text
FROM bookings b
JOIN shops s ON s.id = b.shop_id
WHERE b.id = @booking_id;

-- name: GetBookingCustomerID :one
SELECT customer_id FROM bookings WHERE id = @id;

-- name: GetBookingScheduleInfo :one
SELECT shop_id, status::text, scheduled_time, total_estimated_duration
FROM bookings WHERE id = @id;

-- name: SetBookingStatus :exec
UPDATE bookings SET status = @status::booking_status, updated_at = NOW() WHERE id = @id;

-- name: RejectBookingWithReason :exec
UPDATE bookings SET status = 'rejected', rejection_reason = @reason, updated_at = NOW() WHERE id = @id;

-- name: CancelBookingWithReason :exec
UPDATE bookings SET status = 'cancelled', cancellation_reason = @reason, updated_at = NOW() WHERE id = @id;

-- name: UpdateBookingScheduledTime :exec
UPDATE bookings SET scheduled_time = @scheduled_time, updated_at = NOW() WHERE id = @id;

-- ---- technician assignment ----

-- name: CheckTechnicianActiveForShop :one
SELECT EXISTS(SELECT 1 FROM technicians WHERE id = @technician_id AND shop_id = @shop_id AND is_active = true);

-- name: InsertBookingAssignment :exec
INSERT INTO booking_assignments (booking_id, technician_id) VALUES (@booking_id, @technician_id);

-- name: ListBookingAssignedTechnicianIDs :many
SELECT technician_id FROM booking_assignments WHERE booking_id = @booking_id;

-- name: DeleteBookingAssignmentForTechnician :exec
DELETE FROM booking_assignments WHERE booking_id = @booking_id AND technician_id = @technician_id;

-- ---- technician tasks ----

-- name: ListTechnicianTasks :many
SELECT b.id, b.code, s.name AS shop_name, s.service_mode::text AS shop_service_mode,
       cu.full_name AS customer_name, COALESCE(cu.profile_image_url, '') AS customer_profile_image_url,
       b.type::text, b.status::text,
       b.scheduled_time, b.total_estimated_duration, b.updated_at,
       COALESCE(b.address_line, '') AS address_line,
       COALESCE(s.address_line, '') AS shop_address_line,
       ARRAY(
           SELECT bs.service_name
           FROM booking_services bs
           WHERE bs.booking_id = b.id
           ORDER BY bs.added_at
       )::text[] AS service_names,
       COALESCE(
           (SELECT SUM(bs.min_price::numeric * bs.quantity)
            FROM booking_services bs
            WHERE bs.booking_id = b.id),
           0
       )::float8 AS estimated_min_total,
       COALESCE(
           (SELECT SUM(COALESCE(bs.max_price::numeric, bs.min_price::numeric) * bs.quantity)
            FROM booking_services bs
            WHERE bs.booking_id = b.id),
           0
       )::float8 AS estimated_max_total,
       COALESCE(inv.total, -1)::float8 AS invoice_total,
       COALESCE(actual.actual_duration_minutes, -1)::int AS actual_duration_minutes,
       COALESCE(EXTRACT(EPOCH FROM completed_log.completed_at), -1)::bigint AS completed_at_epoch
FROM booking_assignments ba
JOIN technicians t ON t.id = ba.technician_id
JOIN bookings b ON b.id = ba.booking_id
JOIN shops s ON s.id = b.shop_id
JOIN users cu ON cu.id = b.customer_id
LEFT JOIN LATERAL (
    SELECT i.total FROM invoices i
    WHERE i.booking_id = b.id AND i.status = 'finalized'
    LIMIT 1
) inv ON true
LEFT JOIN LATERAL (
    SELECT MIN(created_at) AS completed_at
    FROM booking_status_logs
    WHERE booking_id = b.id AND status = 'completed'
) completed_log ON true
LEFT JOIN LATERAL (
    SELECT ROUND(EXTRACT(EPOCH FROM (completed.completed_at - start_log.start_at)) / 60.0)::int AS actual_duration_minutes
    FROM (
        SELECT COALESCE(
            MIN(created_at) FILTER (WHERE status = 'checking'),
            MIN(created_at) FILTER (WHERE status = 'repairing')
        ) AS start_at
        FROM booking_status_logs
        WHERE booking_id = b.id
    ) start_log
    CROSS JOIN (
        SELECT MIN(created_at) AS completed_at
        FROM booking_status_logs
        WHERE booking_id = b.id AND status = 'completed'
    ) completed
    WHERE start_log.start_at IS NOT NULL
      AND completed.completed_at IS NOT NULL
      AND completed.completed_at >= start_log.start_at
) actual ON true
WHERE t.user_id = @technician_user_id
ORDER BY b.scheduled_time DESC;

-- name: GetTechnicianTaskDetail :one
SELECT b.id, b.code, s.name AS shop_name,
       cu.full_name AS customer_name, COALESCE(cu.phone_number, '') AS customer_phone,
       COALESCE(cu.profile_image_url, '') AS customer_profile_image_url,
       COALESCE(b.customer_note, '') AS customer_note,
       b.type::text, b.status::text,
       b.scheduled_time, b.total_estimated_duration,
       COALESCE(b.address_line, '') AS address_line,
       COALESCE(ST_X(b.location::geometry), 0)::float8 AS longitude,
       COALESCE(ST_Y(b.location::geometry), 0)::float8 AS latitude,
       COALESCE(s.address_line, '') AS shop_address_line,
       COALESCE(ST_X(s.location::geometry), 0)::float8 AS shop_longitude,
       COALESCE(ST_Y(s.location::geometry), 0)::float8 AS shop_latitude
FROM booking_assignments ba
JOIN technicians t ON t.id = ba.technician_id
JOIN bookings b ON b.id = ba.booking_id
JOIN shops s ON s.id = b.shop_id
JOIN users cu ON cu.id = b.customer_id
WHERE b.id = @booking_id AND t.user_id = @technician_user_id;

-- name: ListTaskAssignedTechnicians :many
SELECT t.id, u.id AS user_id, u.full_name, COALESCE(u.phone_number, '') AS phone_number,
       COALESCE(u.profile_image_url, '') AS profile_image_url, t.is_active
FROM booking_assignments ba
JOIN technicians t ON t.id = ba.technician_id
JOIN users u ON u.id = t.user_id
WHERE ba.booking_id = @booking_id
ORDER BY ba.assigned_at ASC;

-- name: ListBookingStatusLogs :many
SELECT bsl.id AS id, bsl.status::text AS status, bsl.note AS note, bsl.created_at AS created_at,
       u.full_name AS technician_name, u.id AS technician_user_id
FROM booking_status_logs bsl
LEFT JOIN technicians t ON t.id = bsl.technician_id
LEFT JOIN users u ON u.id = t.user_id
WHERE bsl.booking_id = @booking_id
ORDER BY bsl.created_at ASC;

-- name: InsertBookingStatusLog :exec
INSERT INTO booking_status_logs (booking_id, status, note)
VALUES (@booking_id, @status::booking_status, NULLIF(@note::text, ''));

-- name: GetTechnicianTaskStatus :one
SELECT b.status::text
FROM booking_assignments ba
JOIN technicians t ON t.id = ba.technician_id
JOIN bookings b ON b.id = ba.booking_id
WHERE b.id = @booking_id AND t.user_id = @technician_user_id;

-- ---- repair report / invoice auto-create ----

-- name: InsertRepairReportIfNotExists :exec
INSERT INTO repair_reports (booking_id) VALUES (@booking_id) ON CONFLICT (booking_id) DO NOTHING;

-- name: InsertInvoiceIfNotExists :one
INSERT INTO invoices (code, booking_id) VALUES (@code, @booking_id) ON CONFLICT (booking_id) DO NOTHING RETURNING id;

-- name: InsertInvoiceItemsFromBookingServices :exec
INSERT INTO invoice_items
       (invoice_id, name, quantity, unit_price, sort_order, booking_service_id)
SELECT @invoice_id, bs.service_name, bs.quantity, bs.min_price,
       ROW_NUMBER() OVER (ORDER BY bs.added_at), bs.id
FROM   booking_services bs
WHERE  bs.booking_id = @booking_id AND bs.status != 'cancelled';

-- name: RecalculateInvoiceTotals :exec
WITH new_sub AS (
    SELECT COALESCE(SUM(unit_price * quantity), 0) AS sub
    FROM   invoice_items
    WHERE  invoice_id = @invoice_id
)
UPDATE invoices SET
    subtotal   = new_sub.sub,
    total      = GREATEST(0, new_sub.sub - invoices.discount),
    updated_at = NOW()
FROM new_sub
WHERE invoices.id = @invoice_id;

-- name: IsInvoiceFinalizedForBooking :one
SELECT EXISTS(
    SELECT 1 FROM invoices WHERE booking_id = @booking_id AND status = 'finalized'
);

-- name: HasRepairReportSummary :one
SELECT EXISTS(
    SELECT 1 FROM repair_reports
    WHERE booking_id = @booking_id AND summary IS NOT NULL AND summary != ''
);

-- ---- reschedule requests ----

-- name: CheckPendingRescheduleExists :one
SELECT EXISTS(SELECT 1 FROM reschedule_requests WHERE booking_id = @booking_id AND status = 'pending');

-- GetPendingRescheduleRequestForBooking returns the most recent reschedule
-- request for a booking only if it is pending or rejected. If the latest
-- request was approved, no row is returned — preventing a stale rejected
-- entry from resurfacing after a subsequent approval.
-- name: GetPendingRescheduleRequestForBooking :one
WITH latest AS (
    SELECT rr2.id FROM reschedule_requests rr2
    WHERE rr2.booking_id = @booking_id
    ORDER BY COALESCE(rr2.responded_at, rr2.requested_at) DESC
    LIMIT 1
)
SELECT rr.id, rr.booking_id, rr.requester_id, u.full_name AS requester_name,
       rr.responder_id, rr.proposed_time, COALESCE(rr.reason, '') AS reason,
       COALESCE(rr.rejection_reason, '') AS rejection_reason,
       rr.status::text, rr.requested_at
FROM reschedule_requests rr
JOIN users u ON u.id = rr.requester_id
JOIN latest ON latest.id = rr.id
WHERE rr.status IN ('pending', 'rejected');

-- ExpirePendingRescheduleRequests auto-declines any reschedule proposal
-- still awaiting a response once the booking itself is rejected or
-- cancelled, so a stale "pending" request can't later be approved against
-- a booking that's no longer active.
-- name: ExpirePendingRescheduleRequests :exec
UPDATE reschedule_requests
SET status = 'rejected', rejection_reason = 'booking is no longer active', responded_at = NOW()
WHERE booking_id = @booking_id AND status = 'pending';

-- name: InsertRescheduleRequest :one
INSERT INTO reschedule_requests (booking_id, requester_id, responder_id, proposed_time, reason)
VALUES (@booking_id, @requester_id, @responder_id, @proposed_time, NULLIF(@reason::text, ''))
RETURNING id, booking_id, requester_id, responder_id, proposed_time,
          COALESCE(reason, '') AS reason, status::text, requested_at;

-- name: GetRescheduleRequestForRespond :one
SELECT booking_id, requester_id, responder_id, proposed_time, status::text
FROM reschedule_requests
WHERE id = @id;

-- name: UpdateRescheduleRequestApproved :one
UPDATE reschedule_requests
SET status = 'approved', responder_id = @responder_id, responded_at = NOW()
WHERE id = @id
RETURNING requester_id;

-- name: UpdateRescheduleRequestRejected :one
UPDATE reschedule_requests
SET status = 'rejected', rejection_reason = NULLIF(@reason::text, ''),
    responder_id = @responder_id, responded_at = NOW()
WHERE id = @id
RETURNING requester_id;

-- InsertResolvedRescheduleRequest logs a customer's instant pending-stage
-- reschedule (RescheduleDirectly) as an already-approved record, for audit
-- history alongside the formal request/respond flow used post-confirmation.
-- name: InsertResolvedRescheduleRequest :exec
INSERT INTO reschedule_requests (booking_id, requester_id, proposed_time, status, responded_at)
VALUES (@booking_id, @requester_id, @proposed_time, 'approved', NOW());
