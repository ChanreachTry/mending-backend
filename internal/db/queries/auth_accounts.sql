-- name: CreateAuthAccount :exec
INSERT INTO auth_accounts (
  user_id,
  provider,
  provider_user_id,
  password_hash
) VALUES (
  @user_id,
  @provider,
  @provider_user_id,
  @password_hash
);

-- name: GetAuthAccountByProvider :one
SELECT
  id,
  user_id,
  provider,
  provider_user_id,
  created_at,
  updated_at
FROM auth_accounts
WHERE provider = @provider AND provider_user_id = @provider_user_id
LIMIT 1;

-- name: GetLocalAccountByUsername :one
SELECT aa.* FROM auth_accounts aa
JOIN users u ON u.id = aa.user_id
WHERE aa.provider = 'local' AND u.username = @username
LIMIT 1;

-- name: GetLocalAccountByUserID :one
SELECT * FROM auth_accounts
WHERE user_id = @user_id AND provider = 'local'
LIMIT 1;

-- name: UpdatePasswordHash :exec
UPDATE auth_accounts
SET password_hash = @password_hash, password_changed_at = NOW()
WHERE user_id = @user_id AND provider = 'local';
