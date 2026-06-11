-- name: CreateNotification :one
INSERT INTO notifications (user_id, type, title, body, metadata)
VALUES (@user_id, @type, @title, @body, @metadata)
RETURNING id, user_id, type, title, body, metadata, read_at, created_at;

-- name: GetAdminUsers :many
SELECT u.id, u.email, u.full_name
FROM users u
INNER JOIN user_roles ur ON ur.user_id = u.id
INNER JOIN roles r ON r.id = ur.role_id
WHERE r.name = 'admin';

-- name: ListNotifications :many
SELECT id, user_id, type, title, body, metadata, read_at, created_at
FROM notifications
WHERE user_id = @user_id
ORDER BY created_at DESC
LIMIT @lim OFFSET @off;

-- name: GetUnreadNotificationCount :one
SELECT COUNT(*) FROM notifications
WHERE user_id = @user_id AND read_at IS NULL;

-- name: MarkNotificationRead :exec
UPDATE notifications SET read_at = NOW()
WHERE id = @id AND user_id = @user_id;

-- name: MarkAllNotificationsRead :exec
UPDATE notifications SET read_at = NOW()
WHERE user_id = @user_id AND read_at IS NULL;
