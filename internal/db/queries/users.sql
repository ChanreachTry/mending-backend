-- name: CreateUser :one
INSERT INTO users (
  full_name,
  username,
  email,
  phone_number,
  profile_image_url,
  is_email_verified,
  is_profile_complete
) VALUES (
  @full_name,
  @username,
  @email,
  @phone_number,
  @profile_image_url,
  @is_email_verified,
  @is_profile_complete
)
RETURNING *;

-- name: GetUserByID :one
SELECT * FROM users
WHERE id = @id
LIMIT 1;

-- name: GetUserByEmail :one
SELECT * FROM users
WHERE email = @email
LIMIT 1;

-- name: CompleteUserProfile :one
UPDATE users SET
  full_name           = @full_name,
  phone_number        = @phone_number,
  profile_image_url   = @profile_image_url,
  is_profile_complete = TRUE
WHERE id = @id
RETURNING *;

-- name: UpdateUserProfile :one
UPDATE users SET
  full_name           = @full_name,
  username            = @username,
  phone_number        = @phone_number,
  profile_image_url   = @profile_image_url
WHERE id = @id
RETURNING *;

-- name: MarkEmailVerified :exec
UPDATE users SET
  is_email_verified = TRUE
WHERE id = @id;

-- name: UpdateUserEmail :one
UPDATE users SET
  email = @email,
  is_email_verified = FALSE
WHERE id = @id
RETURNING *;

-- name: MangleUsernameForDeactivation :exec
-- Frees the username for reuse when a technician account is deactivated:
-- users.username is globally UNIQUE and the row is never hard-deleted, so
-- without this the original username stays reserved forever. The account
-- is already unusable (is_active = FALSE blocks login), so the new value
-- only needs to stay unique, not human-facing.
UPDATE users SET
  username = username || '_deleted_' || left(id::text, 8)
WHERE id = @id;

-- name: PatchUserProfile :exec
UPDATE users SET
  full_name         = CASE WHEN @full_name::text <> '' THEN @full_name::text ELSE full_name END,
  phone_number      = CASE WHEN @phone_number::text <> '' THEN @phone_number::text ELSE phone_number END,
  profile_image_url = CASE WHEN @profile_image_url::text <> '' THEN @profile_image_url::text ELSE profile_image_url END
WHERE id = @id;

-- name: CheckUsernameExists :one
SELECT EXISTS(SELECT 1 FROM users WHERE username = @username);

-- name: CheckEmailExistsExcluding :one
SELECT EXISTS(SELECT 1 FROM users WHERE email = @email AND id != @exclude_user_id);

-- name: PatchTechnicianUser :exec
UPDATE users SET
  full_name         = COALESCE(sqlc.narg(full_name), full_name),
  username          = COALESCE(sqlc.narg(username), username),
  phone_number      = COALESCE(sqlc.narg(phone_number), phone_number),
  profile_image_url = COALESCE(sqlc.narg(profile_image_url), profile_image_url),
  email             = COALESCE(sqlc.narg(email), email),
  updated_at        = NOW()
WHERE id = @id;
