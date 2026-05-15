-- name: UpsertAuthAccount :one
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
)
ON CONFLICT (provider, provider_user_id) DO UPDATE SET
  updated_at       = NOW()
RETURNING *;

-- name: GetAuthAccountByProvider :one
SELECT * FROM auth_accounts
WHERE provider = @provider
  AND provider_user_id = @provider_user_id
LIMIT 1;
