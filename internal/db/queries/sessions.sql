-- name: CreateSession :one
INSERT INTO sessions (
  user_id,
  token_hash,
  expires_at
) VALUES (
  @user_id,
  @token_hash,
  @expires_at
)
RETURNING *;

-- name: GetSessionByTokenHash :one
SELECT
  s.id,
  s.user_id,
  s.token_hash,
  s.expires_at,
  s.created_at,
  u.id AS user_id,
  u.first_name,
  u.last_name,
  u.username,
  u.email,
  u.profile_image_url,
  u.profile_complete
FROM sessions s
JOIN users u ON s.user_id = u.id
WHERE s.token_hash = @token_hash
  AND s.expires_at > NOW()
LIMIT 1;

-- name: DeleteSession :exec
DELETE FROM sessions
WHERE token_hash = @token_hash;

-- name: DeleteAllUserSessions :exec
DELETE FROM sessions
WHERE user_id = @user_id;

-- name: DeleteExpiredSessions :exec
DELETE FROM sessions
WHERE expires_at < NOW();
