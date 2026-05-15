-- name: UpsertUser :one
INSERT INTO users (
  first_name, 
  last_name,
  username,
  email,
  email_verified,
  phone_number,
  profile_image_url,
  profile_complete
) VALUES (
  @first_name,
  @last_name,
  @username,
  @email,
  @email_verified,
  @phone_number,
  @profile_image_url,
  @profile_complete
)
ON CONFLICT (email) DO UPDATE SET
  first_name        = EXCLUDED.first_name,
  last_name         = EXCLUDED.last_name,
  username          = EXCLUDED.username,
  email_verified    = EXCLUDED.email_verified,
  phone_number      = EXCLUDED.phone_number,
  profile_image_url = EXCLUDED.profile_image_url,
  profile_complete  = EXCLUDED.profile_complete,
  updated_at        = NOW()
RETURNING *;

-- name: GetUserByID :one
SELECT * FROM users
WHERE id = @id
LIMIT 1;

-- name: GetUserByEmail :one
SELECT * FROM users
WHERE email = @email
LIMIT 1;

-- name: UpdateUserProfile :one
UPDATE users SET
  first_name        = @first_name,
  last_name         = @last_name,
  username          = @username,
  phone_number      = @phone_number,
  profile_image_url = @profile_image_url,
  profile_complete  = TRUE,
  updated_at        = NOW()
WHERE id = @id
RETURNING *;
