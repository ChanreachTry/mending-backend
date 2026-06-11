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
