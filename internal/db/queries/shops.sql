-- name: CreateShop :one
INSERT INTO shops (
  owner_id,
  name,
  description,
  profile_image_url,
  cover_image_url,
  address_line,
  location,
  service_mode
) VALUES (
  @owner_id,
  @name,
  @description,
  @profile_image_url,
  @cover_image_url,
  @address_line,
  ST_SetSRID(ST_MakePoint(@longitude, @latitude), 4326),
  @service_mode::service_mode
)
RETURNING id;

-- name: CreateShopContact :exec
INSERT INTO shop_contacts (
  shop_id,
  type, label,
  value,
  sort_order
) VALUES (
  @shop_id,
  @contact_type::contact_type,
  @label,
  @value,
  @sort_order
);

-- name: CreateShopCategory :exec
INSERT INTO shop_categories (shop_id, category_id)
VALUES (@shop_id, @category_id);

-- name: CreateShopOperatingHour :exec
INSERT INTO shop_operating_hours (
  shop_id,
  day_of_week,
  open_time,
  close_time,
  is_closed
) VALUES (
  @shop_id,
  @day_of_week,
  @open_time,
  @close_time,
  @is_closed
);

-- name: HasShopByOwnerID :one
SELECT EXISTS(
  SELECT 1 FROM shops
  WHERE owner_id = @owner_id
);

-- name: GetOwnerShopState :one
SELECT id, status::text AS status FROM shops
WHERE owner_id = @owner_id;

-- name: GetMyShop :one
SELECT
  s.id,
  s.name,
  s.status::text AS status,
  sr.id AS registration_id,
  sr.status::text AS registration_status
FROM shops s
JOIN shop_registrations sr ON sr.shop_id = s.id
WHERE s.owner_id = @owner_id
ORDER BY sr.submitted_at DESC
LIMIT 1;

-- name: GetMyRegistration :one
SELECT
  s.id,
  s.name,
  s.status::text AS status,
  COALESCE(s.description, '') AS description,
  s.address_line,
  s.service_mode::text AS service_mode,
  COALESCE(s.profile_image_url, '') AS profile_image_url,
  COALESCE(s.cover_image_url, '') AS cover_image_url,
  sr.id AS registration_id,
  sr.status::text AS registration_status,
  COALESCE(sr.rejection_reason, '') AS rejection_reason,
  sr.submitted_at,
  sr.reviewed_at
FROM shops s
JOIN shop_registrations sr ON sr.shop_id = s.id
WHERE s.owner_id = @owner_id
ORDER BY sr.submitted_at DESC
LIMIT 1;

-- name: GetShopProfileByOwner :one
SELECT
  s.id,
  s.name,
  s.status::text AS status,
  COALESCE(s.description, '') AS description,
  s.address_line,
  COALESCE(ST_X(s.location::geometry), 0)::float8 AS longitude,
  COALESCE(ST_Y(s.location::geometry), 0)::float8 AS latitude,
  s.service_mode::text AS service_mode,
  COALESCE(s.profile_image_url, '') AS profile_image_url,
  COALESCE(s.cover_image_url, '') AS cover_image_url,
  s.average_rating::float8 AS average_rating,
  s.review_count,
  s.created_at,
  s.updated_at
FROM shops s
WHERE s.owner_id = @owner_id;

-- name: GetShopProfileByID :one
SELECT
  s.id,
  s.name,
  s.status::text AS status,
  COALESCE(s.description, '') AS description,
  s.address_line,
  COALESCE(ST_X(s.location::geometry), 0)::float8 AS longitude,
  COALESCE(ST_Y(s.location::geometry), 0)::float8 AS latitude,
  s.service_mode::text AS service_mode,
  COALESCE(s.profile_image_url, '') AS profile_image_url,
  COALESCE(s.cover_image_url, '') AS cover_image_url,
  s.average_rating::float8 AS average_rating,
  s.review_count,
  s.created_at,
  s.updated_at
FROM shops s
WHERE s.id = @id AND s.status = 'approved';

-- name: ListShopContacts :many
SELECT 
  id,
  type::text AS type,
  COALESCE(label, '') AS label,
  value,
  sort_order
FROM shop_contacts
WHERE shop_id = @shop_id
ORDER BY sort_order;

-- name: ListShopOperatingHours :many
SELECT 
  id,
  day_of_week,
  open_time,
  close_time,
  is_closed
FROM shop_operating_hours
WHERE shop_id = @shop_id
ORDER BY day_of_week;

-- name: GetShopCategories :many
SELECT c.id, c.name
FROM shop_categories sc
JOIN categories c ON c.id = sc.category_id
WHERE sc.shop_id = @shop_id
ORDER BY c.name;

-- name: GetShopServiceMode :one
SELECT service_mode::text AS service_mode FROM shops
WHERE id = @id;

-- name: PatchShopProfile :one
UPDATE shops SET
  name              = CASE WHEN @name::text <> '' THEN @name::text ELSE name END,
  description       = CASE WHEN @description::text <> '' THEN @description::text ELSE description END,
  address_line      = CASE WHEN @address_line::text <> '' THEN @address_line::text ELSE address_line END,
  location          = CASE WHEN @address_line::text <> '' THEN ST_SetSRID(ST_MakePoint(@longitude::float8, @latitude::float8), 4326) ELSE location END,
  service_mode      = CASE WHEN @service_mode::text <> '' THEN @service_mode::service_mode ELSE service_mode END,
  profile_image_url = CASE WHEN @profile_image_url::text <> '' THEN @profile_image_url::text ELSE profile_image_url END,
  cover_image_url   = CASE WHEN @cover_image_url::text <> '' THEN @cover_image_url::text ELSE cover_image_url END
WHERE owner_id = @owner_id
RETURNING id;

-- name: DeleteShopContacts :exec
DELETE FROM shop_contacts
WHERE shop_id = @shop_id;

-- name: DeleteShopOperatingHours :exec
DELETE FROM shop_operating_hours
WHERE shop_id = @shop_id;

-- name: DeleteShopCategoriesByShop :exec
DELETE FROM shop_categories
WHERE shop_id = @shop_id;

-- name: GetShopName :one
SELECT name FROM shops
WHERE id = @id;

-- name: ResetShopStatusToPending :exec
UPDATE shops SET
  status = 'pending'
WHERE id = @id;

-- name: SetShopStatus :exec
UPDATE shops SET status = @status::shop_status, updated_at = NOW()
WHERE id = @id;

-- name: GetOwnerAndShopName :one
SELECT u.id, u.full_name, COALESCE(u.email, '') AS email, s.name AS shop_name
FROM users u, shops s
WHERE u.id = @owner_id AND s.id = @shop_id;

-- name: DiscoverShops :many
WITH filtered AS (
  SELECT
    s.id,
    s.name,
    COALESCE(s.profile_image_url, '') AS profile_image_url,
    COALESCE(s.cover_image_url, '') AS cover_image_url,
    s.address_line,
    COALESCE(ST_Y(s.location::geometry), 0)::float8 AS latitude,
    COALESCE(ST_X(s.location::geometry), 0)::float8 AS longitude,
    s.service_mode::text AS service_mode,
    s.average_rating::float8 AS average_rating,
    s.review_count,
    MIN(sv.min_price)::float8 AS price_min,
    MAX(COALESCE(sv.max_price, sv.min_price))::float8 AS price_max,
    array_remove(array_agg(DISTINCT c.name), NULL)::text[] AS category_names,
    array_remove(array_agg(DISTINCT sv.name), NULL)::text[] AS service_names,
    COALESCE(MAX(origin_dist.distance_km), -1)::float8 AS distance_km
  FROM shops s
  JOIN services sv ON sv.shop_id = s.id
  LEFT JOIN shop_categories sc ON sc.shop_id = s.id
  LEFT JOIN categories c ON c.id = sc.category_id
  LEFT JOIN LATERAL (
    SELECT ST_Distance(
      s.location,
      ST_SetSRID(ST_MakePoint(sqlc.narg('lng')::float8, sqlc.narg('lat')::float8), 4326)::geography
    ) / 1000.0 AS distance_km
    WHERE sqlc.narg('lat')::float8 IS NOT NULL AND sqlc.narg('lng')::float8 IS NOT NULL
  ) origin_dist ON true
  WHERE s.status = 'approved'
    AND s.owner_id != @exclude_owner_id
    AND (
      sqlc.narg('search')::text IS NULL
      OR s.name ILIKE '%' || sqlc.narg('search')::text || '%'
      OR s.address_line ILIKE '%' || sqlc.narg('search')::text || '%'
      OR EXISTS (
        SELECT 1 FROM shop_categories sc2
        JOIN categories c2 ON c2.id = sc2.category_id
        WHERE sc2.shop_id = s.id AND c2.name ILIKE '%' || sqlc.narg('search')::text || '%'
      )
      OR EXISTS (
        SELECT 1 FROM services sv2
        WHERE sv2.shop_id = s.id AND sv2.name ILIKE '%' || sqlc.narg('search')::text || '%'
      )
    )
  GROUP BY s.id, s.name, s.profile_image_url, s.cover_image_url, s.address_line, s.location, s.service_mode, s.average_rating, s.review_count
)
SELECT
  id,
  name,
  profile_image_url,
  cover_image_url,
  address_line,
  latitude,
  longitude,
  service_mode,
  average_rating,
  review_count,
  price_min,
  price_max,
  category_names,
  service_names,
  distance_km,
  COUNT(*) OVER()::bigint AS total_count
FROM filtered
WHERE
  (cardinality(@categories::text[]) = 0 OR category_names && @categories::text[])
  AND (sqlc.narg('min_rating')::float8 IS NULL OR average_rating >= sqlc.narg('min_rating')::float8)
  AND (sqlc.narg('price_min')::float8 IS NULL OR price_max >= sqlc.narg('price_min')::float8)
  AND (sqlc.narg('price_max')::float8 IS NULL OR price_min <= sqlc.narg('price_max')::float8)
  AND (sqlc.narg('max_distance_km')::float8 IS NULL OR distance_km <= sqlc.narg('max_distance_km')::float8)
ORDER BY
  CASE WHEN @sort_by::text = 'distance' THEN distance_km END ASC NULLS LAST,
  average_rating DESC,
  review_count DESC
LIMIT @page_limit OFFSET @page_offset;
