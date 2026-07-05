-- name: CreateNotification :one
INSERT INTO notifications (
  user_id,
  role,
  type,
  title,
  body,
  metadata
) VALUES (
  @user_id,
  @role,
  @type,
  @title,
  @body,
  @metadata
) RETURNING *;

-- name: GetAdminUsers :many
SELECT u.id, u.email, u.full_name
FROM users u
INNER JOIN user_roles ur ON ur.user_id = u.id
INNER JOIN roles r ON r.id = ur.role_id
WHERE r.name = 'admin';

-- name: ListNotifications :many
SELECT * FROM notifications
WHERE user_id = @user_id AND role = @role
ORDER BY created_at DESC LIMIT @lim OFFSET @off;

-- name: GetUnreadNotificationCount :one
SELECT COUNT(*) FROM notifications
WHERE user_id = @user_id AND role = @role AND read_at IS NULL;

-- name: MarkNotificationRead :exec
UPDATE notifications
SET read_at = NOW()
WHERE id = @id AND user_id = @user_id AND role = @role;

-- name: MarkAllNotificationsRead :exec
UPDATE notifications
SET read_at = NOW()
WHERE user_id = @user_id AND role = @role AND read_at IS NULL;
