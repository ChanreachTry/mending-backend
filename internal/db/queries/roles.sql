-- name: GetRoleByName :one
SELECT * FROM roles
WHERE name = @name
LIMIT 1;

-- name: AssignRoleToUser :one
INSERT INTO user_roles (user_id, role_id)
VALUES (@user_id, @role_id)
ON CONFLICT (user_id, role_id) DO NOTHING
RETURNING *;

-- name: GetUserRoles :many
SELECT r.id, r.name, r.description
FROM roles r
JOIN user_roles ur ON ur.role_id = r.id
WHERE ur.user_id = @user_id;
