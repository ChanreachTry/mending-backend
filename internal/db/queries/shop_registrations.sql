-- name: CreateShopRegistration :one
INSERT INTO shop_registrations (shop_id, submitter_id)
VALUES (@shop_id, @submitter_id)
RETURNING *;

-- name: CountShopRegistrations :one
SELECT COUNT(*)
FROM shop_registrations sr
WHERE @status::text = '' OR sr.status::text = @status;

-- name: ListShopRegistrations :many
SELECT
  sr.id,
  sr.status::text AS status,
  sr.submitted_at,
  sr.reviewed_at,
  s.id AS shop_id,
  s.name AS shop_name,
  u.id AS owner_id,
  u.full_name AS owner_full_name,
  COALESCE(u.email, '') AS owner_email,
  COALESCE(u.profile_image_url, '') AS owner_profile_image_url
FROM shop_registrations sr
JOIN shops s ON s.id = sr.shop_id
JOIN users u ON u.id = sr.submitter_id
WHERE @status::text = '' OR sr.status::text = @status
ORDER BY sr.submitted_at DESC
LIMIT @lim OFFSET @off;

-- name: GetShopRegistrationDetail :one
SELECT
  sr.id,
  sr.status::text AS status,
  COALESCE(sr.rejection_reason, '') AS rejection_reason,
  sr.submitted_at,
  sr.reviewed_at,
  s.id AS shop_id,
  s.name AS shop_name,
  s.status::text AS shop_status,
  COALESCE(s.description, '') AS shop_description,
  s.address_line,
  COALESCE(ST_X(s.location::geometry), 0)::float8 AS longitude,
  COALESCE(ST_Y(s.location::geometry), 0)::float8 AS latitude,
  s.service_mode::text AS service_mode,
  COALESCE(s.profile_image_url, '') AS shop_profile_image_url,
  COALESCE(s.cover_image_url, '') AS shop_cover_image_url,
  s.created_at AS shop_created_at,
  u.id AS owner_id,
  u.full_name AS owner_full_name,
  COALESCE(u.email, '') AS owner_email,
  COALESCE(u.phone_number, '') AS owner_phone_number,
  COALESCE(u.profile_image_url, '') AS owner_profile_image_url
FROM shop_registrations sr
JOIN shops s ON s.id = sr.shop_id
JOIN users u ON u.id = sr.submitter_id
WHERE sr.id = @id;

-- name: ApproveShopRegistration :one
UPDATE shop_registrations
SET status           = 'approved'::registration_status,
    reviewer_id      = @reviewer_id,
    rejection_reason = NULL,
    reviewed_at      = NOW()
WHERE id = @id AND status = 'pending'::registration_status
RETURNING shop_id, submitter_id;

-- name: RejectShopRegistration :one
UPDATE shop_registrations
SET status           = 'rejected'::registration_status,
    reviewer_id      = @reviewer_id,
    rejection_reason = @rejection_reason,
    reviewed_at      = NOW()
WHERE id = @id AND status = 'pending'::registration_status
RETURNING shop_id, submitter_id;

-- name: ShopRegistrationExists :one
SELECT EXISTS(SELECT 1 FROM shop_registrations WHERE id = @id);
