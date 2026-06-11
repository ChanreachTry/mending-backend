-- name: CreateShopRegistration :one
INSERT INTO shop_registrations (shop_id, submitter_id)
VALUES (@shop_id, @submitter_id)
RETURNING id, shop_id, submitter_id, reviewer_id, status, rejection_reason, submitted_at, reviewed_at;
