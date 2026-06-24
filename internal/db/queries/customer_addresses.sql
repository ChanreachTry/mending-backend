-- name: CreateCustomerAddress :one
INSERT INTO customer_addresses (
  user_id,
  label,
  address_line,
  location,
  is_default
) VALUES (
  @user_id,
  @label,
  @address_line,
  ST_SetSRID(ST_MakePoint(@longitude, @latitude), 4326),
  @is_default
)
RETURNING
  id,
  user_id,
  label,
  address_line,
  ST_X(location::geometry) AS longitude,
  ST_Y(location::geometry) AS latitude,
  is_default,
  created_at,
  updated_at;

-- name: GetCustomerAddresses :many
SELECT
  id,
  user_id,
  label,
  address_line,
  ST_X(location::geometry) AS longitude,
  ST_Y(location::geometry) AS latitude,
  is_default,
  created_at,
  updated_at
FROM customer_addresses
WHERE user_id = @user_id
ORDER BY is_default DESC, created_at DESC;

-- name: GetCustomerAddressByID :one
SELECT
  id,
  user_id,
  label,
  address_line,
  ST_X(location::geometry) AS longitude,
  ST_Y(location::geometry) AS latitude,
  is_default,
  created_at,
  updated_at
FROM customer_addresses
WHERE id = @id AND user_id = @user_id
LIMIT 1;

-- name: UpdateCustomerAddress :one
UPDATE customer_addresses SET
  label        = @label,
  address_line = @address_line,
  location     = ST_SetSRID(ST_MakePoint(@longitude, @latitude), 4326)
WHERE id = @id AND user_id = @user_id
RETURNING
  id,
  user_id,
  label,
  address_line,
  ST_X(location::geometry) AS longitude,
  ST_Y(location::geometry) AS latitude,
  is_default,
  created_at,
  updated_at;

-- name: SetDefaultCustomerAddress :exec
-- The (SELECT count(*) FROM unset) >= 0 clause is always true and matches
-- every row, but it forces the main UPDATE to read from the "unset" CTE,
-- creating a data dependency so Postgres runs it first. Without this,
-- the two writes are unordered (same snapshot) and can momentarily both
-- hold is_default = TRUE, tripping idx_customer_addresses_user_default.
WITH unset AS (
  UPDATE customer_addresses
  SET is_default = FALSE
  WHERE user_id = @user_id AND is_default = TRUE AND id != @id
  RETURNING id
)
UPDATE customer_addresses
SET is_default = TRUE
WHERE customer_addresses.id = @id
  AND customer_addresses.user_id = @user_id
  AND (SELECT count(*) FROM unset) >= 0;

-- name: UnsetDefaultCustomerAddress :exec
UPDATE customer_addresses
SET is_default = FALSE
WHERE id = @id AND user_id = @user_id AND is_default = TRUE;

-- name: DeleteCustomerAddress :exec
DELETE FROM customer_addresses
WHERE id = @id AND user_id = @user_id;
