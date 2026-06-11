-- name: CreateService :one
WITH inserted AS (
  INSERT INTO services (
    shop_id,
    category_id,
    name,
    description,
    pricing_mode,
    min_price,
    max_price,
    service_type,
    service_mode,
    estimated_duration
  ) VALUES (
    @shop_id,
    @category_id,
    @name,
    @description,
    @pricing_mode::pricing_mode,
    @min_price,
    @max_price,
    @service_type::service_type,
    @service_mode::service_mode,
    @estimated_duration
  )
  RETURNING *
)
SELECT
  inserted.id,
  inserted.category_id,
  c.name                              AS category_name,
  inserted.name,
  COALESCE(inserted.description, '')  AS description,
  inserted.pricing_mode::text,
  inserted.min_price::float8,
  inserted.max_price,
  inserted.service_type::text,
  inserted.service_mode::text,
  inserted.estimated_duration,
  inserted.created_at,
  inserted.updated_at
FROM inserted
JOIN categories c ON c.id = inserted.category_id;

-- name: GetServiceByID :one
SELECT
  s.id,
  s.category_id,
  c.name                              AS category_name,
  s.name,
  COALESCE(s.description, '')         AS description,
  s.pricing_mode::text,
  s.min_price::float8,
  s.max_price,
  s.service_type::text,
  s.service_mode::text,
  s.estimated_duration,
  s.created_at,
  s.updated_at
FROM services s
JOIN categories c ON c.id = s.category_id
WHERE s.id = @id AND s.shop_id = @shop_id;

-- name: ListShopServices :many
SELECT
  s.id,
  s.category_id,
  c.name                              AS category_name,
  s.name,
  COALESCE(s.description, '')         AS description,
  s.pricing_mode::text,
  s.min_price::float8,
  s.max_price,
  s.service_type::text,
  s.service_mode::text,
  s.estimated_duration,
  s.created_at,
  s.updated_at
FROM services s
JOIN categories c ON c.id = s.category_id
WHERE s.shop_id = @shop_id
ORDER BY s.service_mode, c.name, s.name;

-- name: UpdateService :execrows
UPDATE services SET
  category_id         = @category_id,
  name                = @name,
  description         = @description,
  pricing_mode        = @pricing_mode::pricing_mode,
  min_price           = @min_price,
  max_price           = @max_price,
  service_type        = @service_type::service_type,
  service_mode        = @service_mode::service_mode,
  estimated_duration  = @estimated_duration
WHERE id = @id AND shop_id = @shop_id;

-- name: DeleteService :execrows
DELETE FROM services
WHERE id = @id AND shop_id = @shop_id;
