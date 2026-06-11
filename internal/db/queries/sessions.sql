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
SELECT sqlc.embed(s), sqlc.embed(u)
FROM sessions s
JOIN users u ON u.id = s.user_id
WHERE s.token_hash = @token_hash
LIMIT 1;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = @token_hash;

-- name: DeleteAllUserSessions :exec
DELETE FROM sessions WHERE user_id = @user_id;

-- name: DeleteExpiredSessions :exec
DELETE FROM sessions WHERE expires_at < NOW();