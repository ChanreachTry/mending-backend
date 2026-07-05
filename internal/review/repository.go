package review

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ChanreachTry/mending-backend/internal/db/sqlc"
)

type Repository interface {
	ListShopReviews(ctx context.Context, shopID uuid.UUID, f ReviewFilter) ([]Review, int64, error)
	GetByBookingID(ctx context.Context, bookingID uuid.UUID) (*Review, error)

	CreateReview(ctx context.Context, customerID, bookingID uuid.UUID, rating int, comment *string, isAnonymous bool, imageURLs []string) (*Review, error)
	UpdateReview(ctx context.Context, bookingID, customerID uuid.UUID, rating int, comment *string, isAnonymous bool, removeImageIDs []uuid.UUID, newImageURLs []string) (*Review, []string, error)
	DeleteReview(ctx context.Context, bookingID, customerID uuid.UUID) ([]string, uuid.UUID, error)

	CreateReply(ctx context.Context, bookingID, ownerID uuid.UUID, comment string) (*ReviewReply, error)
	UpdateReply(ctx context.Context, bookingID, ownerID uuid.UUID, comment string) (*ReviewReply, error)
	DeleteReply(ctx context.Context, bookingID, ownerID uuid.UUID) error

	GetShopOwnerUserID(ctx context.Context, shopID uuid.UUID) (uuid.UUID, error)
	CreateNotification(ctx context.Context, userID uuid.UUID, role, notifType, title, body string, metadata []byte) error
}

type repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return &repository{pool: pool}
}

// ---- helpers ----

// execer is satisfied by both *pgxpool.Pool and pgx.Tx, so recalcShopRating
// can run either standalone or inside an in-flight transaction.
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// recalcShopRating recomputes shops.average_rating and shops.review_count
// from the reviews table. Reviews don't denormalize onto the shop on their
// own, so every create/update/delete must call this to keep shop discovery
// sorting/filtering (which reads those columns directly) accurate.
func recalcShopRating(ctx context.Context, q execer, shopID uuid.UUID) error {
	_, err := q.Exec(ctx, `
		UPDATE shops SET
			average_rating = COALESCE((SELECT ROUND(AVG(rating)::numeric, 2) FROM reviews WHERE shop_id = $1), 0),
			review_count   = (SELECT COUNT(*) FROM reviews WHERE shop_id = $1),
			updated_at     = NOW()
		WHERE id = $1
	`, shopID)
	if err != nil {
		return fmt.Errorf("recalc shop rating: %w", err)
	}
	return nil
}

func (r *repository) fetchImages(ctx context.Context, reviewIDs []uuid.UUID) (map[uuid.UUID][]ReviewImage, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, review_id, image_url, sort_order, uploaded_at
		FROM review_images
		WHERE review_id = ANY($1)
		ORDER BY review_id, sort_order
	`, reviewIDs)
	if err != nil {
		return nil, fmt.Errorf("fetch images: %w", err)
	}
	defer rows.Close()

	m := make(map[uuid.UUID][]ReviewImage)
	for rows.Next() {
		var img ReviewImage
		if err := rows.Scan(&img.ID, &img.ReviewID, &img.ImageURL, &img.SortOrder, &img.UploadedAt); err != nil {
			return nil, fmt.Errorf("scan image: %w", err)
		}
		m[img.ReviewID] = append(m[img.ReviewID], img)
	}
	return m, rows.Err()
}

func (r *repository) fetchReplies(ctx context.Context, reviewIDs []uuid.UUID) (map[uuid.UUID]*ReviewReply, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, review_id, owner_id, comment, created_at, updated_at
		FROM review_replies
		WHERE review_id = ANY($1)
	`, reviewIDs)
	if err != nil {
		return nil, fmt.Errorf("fetch replies: %w", err)
	}
	defer rows.Close()

	m := make(map[uuid.UUID]*ReviewReply)
	for rows.Next() {
		var rp ReviewReply
		if err := rows.Scan(&rp.ID, &rp.ReviewID, &rp.OwnerID, &rp.Comment, &rp.CreatedAt, &rp.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan reply: %w", err)
		}
		m[rp.ReviewID] = &rp
	}
	return m, rows.Err()
}

type scanner interface {
	Scan(dest ...any) error
}

func scanReview(s scanner) (*Review, error) {
	var rv Review
	var bookingID, reviewerID, reviewerName, comment, profileImageURL pgtype.Text
	err := s.Scan(
		&rv.ID, &bookingID, &rv.ShopID, &reviewerID, &reviewerName,
		&rv.Rating, &comment, &rv.CreatedAt, &rv.UpdatedAt,
		&rv.IsAnonymous, &profileImageURL,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrReviewNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan review: %w", err)
	}
	if bookingID.Valid {
		id, _ := uuid.Parse(bookingID.String)
		rv.BookingID = &id
	}
	if !rv.IsAnonymous {
		if reviewerID.Valid {
			id, _ := uuid.Parse(reviewerID.String)
			rv.ReviewerID = &id
		}
		if reviewerName.Valid {
			rv.ReviewerName = &reviewerName.String
		}
		if profileImageURL.Valid {
			rv.ReviewerProfileImageURL = &profileImageURL.String
		}
	}
	if comment.Valid {
		rv.Comment = &comment.String
	}
	rv.Images = []ReviewImage{}
	return &rv, nil
}

const reviewSelectCols = `
	r.id, r.booking_id::text, r.shop_id, r.reviewer_id::text, u.full_name,
	r.rating, r.comment, r.created_at, r.updated_at,
	r.is_anonymous, u.profile_image_url
`

// ---- reads ----

func (r *repository) ListShopReviews(ctx context.Context, shopID uuid.UUID, f ReviewFilter) ([]Review, int64, error) {
	var total int64
	if err := r.pool.QueryRow(ctx,
		"SELECT COUNT(*) FROM reviews WHERE shop_id = $1", shopID,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count reviews: %w", err)
	}

	pageSize := f.PageSize
	if pageSize < 1 || pageSize > 50 {
		pageSize = 10
	}
	page := f.Page
	if page < 1 {
		page = 1
	}

	rows, err := r.pool.Query(ctx, fmt.Sprintf(`
		SELECT %s
		FROM reviews r
		LEFT JOIN users u ON u.id = r.reviewer_id
		WHERE r.shop_id = $1
		ORDER BY r.created_at DESC
		OFFSET $2 LIMIT $3
	`, reviewSelectCols), shopID, (page-1)*pageSize, pageSize)
	if err != nil {
		return nil, 0, fmt.Errorf("list reviews: %w", err)
	}
	defer rows.Close()

	var reviews []Review
	var ids []uuid.UUID
	for rows.Next() {
		rv, err := scanReview(rows)
		if err != nil {
			return nil, 0, err
		}
		reviews = append(reviews, *rv)
		ids = append(ids, rv.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	if len(ids) == 0 {
		return []Review{}, total, nil
	}

	images, err := r.fetchImages(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	replies, err := r.fetchReplies(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	for i := range reviews {
		if imgs, ok := images[reviews[i].ID]; ok {
			reviews[i].Images = imgs
		}
		reviews[i].Reply = replies[reviews[i].ID]
	}
	return reviews, total, nil
}

func (r *repository) GetByBookingID(ctx context.Context, bookingID uuid.UUID) (*Review, error) {
	rv, err := scanReview(r.pool.QueryRow(ctx, fmt.Sprintf(`
		SELECT %s
		FROM reviews r
		LEFT JOIN users u ON u.id = r.reviewer_id
		WHERE r.booking_id = $1
	`, reviewSelectCols), bookingID))
	if err != nil {
		return nil, err
	}

	images, err := r.fetchImages(ctx, []uuid.UUID{rv.ID})
	if err != nil {
		return nil, err
	}
	if imgs, ok := images[rv.ID]; ok {
		rv.Images = imgs
	}

	replies, err := r.fetchReplies(ctx, []uuid.UUID{rv.ID})
	if err != nil {
		return nil, err
	}
	rv.Reply = replies[rv.ID]
	return rv, nil
}

// ---- customer review CRUD ----

func (r *repository) CreateReview(ctx context.Context, customerID, bookingID uuid.UUID, rating int, comment *string, isAnonymous bool, imageURLs []string) (*Review, error) {
	if len(imageURLs) > maxReviewImages {
		return nil, ErrTooManyImages
	}

	var shopID uuid.UUID
	var status string
	err := r.pool.QueryRow(ctx,
		"SELECT shop_id, status::text FROM bookings WHERE id = $1 AND customer_id = $2",
		bookingID, customerID,
	).Scan(&shopID, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrBookingNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get booking: %w", err)
	}
	if status != "completed" {
		return nil, ErrNotReviewable
	}

	commentParam := pgtype.Text{}
	if comment != nil {
		commentParam = pgtype.Text{String: *comment, Valid: true}
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	var reviewID uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO reviews (booking_id, shop_id, reviewer_id, rating, comment, is_anonymous)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id
	`, bookingID, shopID, customerID, rating, commentParam, isAnonymous).Scan(&reviewID); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrReviewExists
		}
		return nil, fmt.Errorf("insert review: %w", err)
	}

	for i, url := range imageURLs {
		if _, err := tx.Exec(ctx, `
			INSERT INTO review_images (review_id, image_url, sort_order)
			VALUES ($1, $2, $3)
		`, reviewID, url, i+1); err != nil {
			return nil, fmt.Errorf("insert image: %w", err)
		}
	}

	if err := recalcShopRating(ctx, tx, shopID); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}
	return r.GetByBookingID(ctx, bookingID)
}

// UpdateReview updates rating/comment, removes the given existing images,
// and adds newImageURLs, all in one transaction. It returns the updated
// review plus the URLs of any removed images, so the caller can clean them
// up from storage.
func (r *repository) UpdateReview(ctx context.Context, bookingID, customerID uuid.UUID, rating int, comment *string, isAnonymous bool, removeImageIDs []uuid.UUID, newImageURLs []string) (*Review, []string, error) {
	commentParam := pgtype.Text{}
	if comment != nil {
		commentParam = pgtype.Text{String: *comment, Valid: true}
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	var reviewID, shopID uuid.UUID
	if err := tx.QueryRow(ctx, `
		UPDATE reviews SET rating = $3, comment = $4, is_anonymous = $5, updated_at = NOW()
		WHERE booking_id = $1 AND reviewer_id = $2
		RETURNING id, shop_id
	`, bookingID, customerID, rating, commentParam, isAnonymous).Scan(&reviewID, &shopID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, ErrReviewNotFound
		}
		return nil, nil, fmt.Errorf("update review: %w", err)
	}

	var removedURLs []string
	for _, imageID := range removeImageIDs {
		var url string
		if err := tx.QueryRow(ctx,
			"DELETE FROM review_images WHERE id = $1 AND review_id = $2 RETURNING image_url",
			imageID, reviewID,
		).Scan(&url); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, nil, ErrImageNotFound
			}
			return nil, nil, fmt.Errorf("delete image: %w", err)
		}
		removedURLs = append(removedURLs, url)
	}

	if len(newImageURLs) > 0 {
		var remaining int
		if err := tx.QueryRow(ctx,
			"SELECT COUNT(*) FROM review_images WHERE review_id = $1", reviewID,
		).Scan(&remaining); err != nil {
			return nil, nil, fmt.Errorf("count images: %w", err)
		}
		if remaining+len(newImageURLs) > maxReviewImages {
			return nil, nil, ErrTooManyImages
		}

		var nextOrder int
		if err := tx.QueryRow(ctx,
			"SELECT COALESCE(MAX(sort_order), 0) FROM review_images WHERE review_id = $1", reviewID,
		).Scan(&nextOrder); err != nil {
			return nil, nil, fmt.Errorf("get next sort order: %w", err)
		}
		for _, url := range newImageURLs {
			nextOrder++
			if _, err := tx.Exec(ctx, `
				INSERT INTO review_images (review_id, image_url, sort_order)
				VALUES ($1, $2, $3)
			`, reviewID, url, nextOrder); err != nil {
				return nil, nil, fmt.Errorf("insert image: %w", err)
			}
		}
	}

	if err := recalcShopRating(ctx, tx, shopID); err != nil {
		return nil, nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, nil, fmt.Errorf("commit tx: %w", err)
	}

	rv, err := r.GetByBookingID(ctx, bookingID)
	if err != nil {
		return nil, nil, err
	}
	return rv, removedURLs, nil
}

func (r *repository) DeleteReview(ctx context.Context, bookingID, customerID uuid.UUID) ([]string, uuid.UUID, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	var reviewID, shopID uuid.UUID
	if err := tx.QueryRow(ctx,
		"SELECT id, shop_id FROM reviews WHERE booking_id = $1 AND reviewer_id = $2",
		bookingID, customerID,
	).Scan(&reviewID, &shopID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, uuid.Nil, ErrReviewNotFound
		}
		return nil, uuid.Nil, fmt.Errorf("get review: %w", err)
	}

	rows, err := tx.Query(ctx, "SELECT image_url FROM review_images WHERE review_id = $1", reviewID)
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("fetch image urls: %w", err)
	}
	var urls []string
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			rows.Close()
			return nil, uuid.Nil, fmt.Errorf("scan url: %w", err)
		}
		urls = append(urls, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, uuid.Nil, err
	}

	if _, err := tx.Exec(ctx, "DELETE FROM reviews WHERE id = $1", reviewID); err != nil {
		return nil, uuid.Nil, fmt.Errorf("delete review: %w", err)
	}

	if err := recalcShopRating(ctx, tx, shopID); err != nil {
		return nil, uuid.Nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, uuid.Nil, fmt.Errorf("commit tx: %w", err)
	}
	return urls, shopID, nil
}

// ---- owner reply CRUD ----

func (r *repository) CreateReply(ctx context.Context, bookingID, ownerID uuid.UUID, comment string) (*ReviewReply, error) {
	var reviewID uuid.UUID
	if err := r.pool.QueryRow(ctx, `
		SELECT rv.id FROM reviews rv
		JOIN shops s ON s.id = rv.shop_id
		WHERE rv.booking_id = $1 AND s.owner_id = $2
	`, bookingID, ownerID).Scan(&reviewID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrReviewNotFound
		}
		return nil, fmt.Errorf("get review for reply: %w", err)
	}

	var rp ReviewReply
	if err := r.pool.QueryRow(ctx, `
		INSERT INTO review_replies (review_id, owner_id, comment)
		VALUES ($1, $2, $3)
		RETURNING id, review_id, owner_id, comment, created_at, updated_at
	`, reviewID, ownerID, comment).Scan(
		&rp.ID, &rp.ReviewID, &rp.OwnerID, &rp.Comment, &rp.CreatedAt, &rp.UpdatedAt,
	); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrReplyExists
		}
		return nil, fmt.Errorf("insert reply: %w", err)
	}
	return &rp, nil
}

func (r *repository) UpdateReply(ctx context.Context, bookingID, ownerID uuid.UUID, comment string) (*ReviewReply, error) {
	var rp ReviewReply
	if err := r.pool.QueryRow(ctx, `
		UPDATE review_replies rr
		SET comment = $3, updated_at = NOW()
		FROM reviews rv
		JOIN shops s ON s.id = rv.shop_id
		WHERE rr.review_id = rv.id AND rv.booking_id = $1 AND s.owner_id = $2
		RETURNING rr.id, rr.review_id, rr.owner_id, rr.comment, rr.created_at, rr.updated_at
	`, bookingID, ownerID, comment).Scan(
		&rp.ID, &rp.ReviewID, &rp.OwnerID, &rp.Comment, &rp.CreatedAt, &rp.UpdatedAt,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrReplyNotFound
		}
		return nil, fmt.Errorf("update reply: %w", err)
	}
	return &rp, nil
}

func (r *repository) DeleteReply(ctx context.Context, bookingID, ownerID uuid.UUID) error {
	tag, err := r.pool.Exec(ctx, `
		DELETE FROM review_replies rr
		USING reviews rv
		JOIN shops s ON s.id = rv.shop_id
		WHERE rr.review_id = rv.id AND rv.booking_id = $1 AND s.owner_id = $2
	`, bookingID, ownerID)
	if err != nil {
		return fmt.Errorf("delete reply: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrReplyNotFound
	}
	return nil
}

// ---- notifications ----

// GetShopOwnerUserID returns the owner's user ID for a given shop ID.
func (r *repository) GetShopOwnerUserID(ctx context.Context, shopID uuid.UUID) (uuid.UUID, error) {
	var ownerID uuid.UUID
	if err := r.pool.QueryRow(ctx, "SELECT owner_id FROM shops WHERE id = $1", shopID).Scan(&ownerID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, ErrBookingNotFound
		}
		return uuid.Nil, fmt.Errorf("get shop owner: %w", err)
	}
	return ownerID, nil
}

// CreateNotification persists a notification row for the notifications page
// / unread count. Paired with Hub.Publish (live SSE push) in service.notify.
func (r *repository) CreateNotification(ctx context.Context, userID uuid.UUID, role, notifType, title, body string, metadata []byte) error {
	_, err := sqlc.New(r.pool).CreateNotification(ctx, sqlc.CreateNotificationParams{
		UserID:   userID,
		Role:     role,
		Type:     notifType,
		Title:    title,
		Body:     body,
		Metadata: metadata,
	})
	if err != nil {
		return fmt.Errorf("create notification: %w", err)
	}
	return nil
}
