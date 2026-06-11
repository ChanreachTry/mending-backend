package admin

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ChanreachTry/mending-backend/internal/db/sqlc"
)

type Repository interface {
	ListRegistrations(ctx context.Context, status string, limit, offset int) ([]RegistrationListItem, int64, error)
	GetRegistrationDetail(ctx context.Context, registrationID uuid.UUID) (*RegistrationDetail, error)
	ApproveRegistration(ctx context.Context, input ReviewInput) (*ReviewNotifyData, error)
	RejectRegistration(ctx context.Context, input ReviewInput) (*ReviewNotifyData, error)
}

type repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return &repository{pool: pool}
}

func (r *repository) ListRegistrations(ctx context.Context, status string, limit, offset int) ([]RegistrationListItem, int64, error) {
	var total int64
	if err := r.pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM shop_registrations sr
		WHERE $1::text = '' OR sr.status::text = $1
	`, status).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count registrations: %w", err)
	}

	rows, err := r.pool.Query(ctx, `
		SELECT
			sr.id, sr.status::text, sr.submitted_at, sr.reviewed_at,
			s.id, s.name,
			u.id, u.full_name, COALESCE(u.email, '')
		FROM shop_registrations sr
		JOIN shops s ON s.id = sr.shop_id
		JOIN users u ON u.id = sr.submitter_id
		WHERE $1::text = '' OR sr.status::text = $1
		ORDER BY sr.submitted_at DESC
		LIMIT $2 OFFSET $3
	`, status, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list registrations: %w", err)
	}
	defer rows.Close()

	var items []RegistrationListItem
	for rows.Next() {
		var item RegistrationListItem
		var reviewedAt pgtype.Timestamptz
		if err := rows.Scan(
			&item.RegistrationID, &item.Status, &item.SubmittedAt, &reviewedAt,
			&item.ShopID, &item.ShopName,
			&item.OwnerID, &item.OwnerFullName, &item.OwnerEmail,
		); err != nil {
			return nil, 0, fmt.Errorf("scan registration row: %w", err)
		}
		if reviewedAt.Valid {
			t := reviewedAt.Time.UTC()
			item.ReviewedAt = &t
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate registrations: %w", err)
	}
	return items, total, nil
}

func (r *repository) GetRegistrationDetail(ctx context.Context, registrationID uuid.UUID) (*RegistrationDetail, error) {
	var d RegistrationDetail
	var reviewedAt pgtype.Timestamptz
	err := r.pool.QueryRow(ctx, `
		SELECT
			sr.id, sr.status::text, COALESCE(sr.rejection_reason, ''),
			sr.submitted_at, sr.reviewed_at,
			s.id, s.name, s.status::text,
			COALESCE(s.description, ''), s.address_line,
			COALESCE(ST_X(s.location::geometry), 0)::float8,
			COALESCE(ST_Y(s.location::geometry), 0)::float8,
			s.service_mode::text,
			COALESCE(s.profile_image_url, ''), COALESCE(s.cover_image_url, ''),
			s.created_at,
			u.id, u.full_name,
			COALESCE(u.email, ''), COALESCE(u.phone_number, '')
		FROM shop_registrations sr
		JOIN shops s ON s.id = sr.shop_id
		JOIN users u ON u.id = sr.submitter_id
		WHERE sr.id = $1
	`, registrationID).Scan(
		&d.RegistrationID, &d.Status, &d.RejectionReason,
		&d.SubmittedAt, &reviewedAt,
		&d.Shop.ID, &d.Shop.Name, &d.Shop.Status,
		&d.Shop.Description, &d.Shop.AddressLine,
		&d.Shop.Longitude, &d.Shop.Latitude,
		&d.Shop.ServiceMode,
		&d.Shop.ProfileImageURL, &d.Shop.CoverImageURL,
		&d.Shop.CreatedAt,
		&d.Owner.ID, &d.Owner.FullName,
		&d.Owner.Email, &d.Owner.PhoneNumber,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrRegistrationNotFound
		}
		return nil, fmt.Errorf("get registration detail: %w", err)
	}
	if reviewedAt.Valid {
		t := reviewedAt.Time.UTC()
		d.ReviewedAt = &t
	}

	d.Shop.Contacts = []ContactEntry{}
	contactRows, err := r.pool.Query(ctx, `
		SELECT id, type::text, COALESCE(label, ''), value, sort_order
		FROM shop_contacts WHERE shop_id = $1 ORDER BY sort_order
	`, d.Shop.ID)
	if err != nil {
		return nil, fmt.Errorf("query contacts: %w", err)
	}
	defer contactRows.Close()
	for contactRows.Next() {
		var c ContactEntry
		if err := contactRows.Scan(&c.ID, &c.Type, &c.Label, &c.Value, &c.SortOrder); err != nil {
			return nil, fmt.Errorf("scan contact: %w", err)
		}
		d.Shop.Contacts = append(d.Shop.Contacts, c)
	}
	if err := contactRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate contacts: %w", err)
	}

	d.Shop.OperatingHours = []OperatingHourEntry{}
	hourRows, err := r.pool.Query(ctx, `
		SELECT id, day_of_week, is_closed, open_time, close_time
		FROM shop_operating_hours WHERE shop_id = $1 ORDER BY day_of_week
	`, d.Shop.ID)
	if err != nil {
		return nil, fmt.Errorf("query operating hours: %w", err)
	}
	defer hourRows.Close()
	for hourRows.Next() {
		var h OperatingHourEntry
		var openTime, closeTime pgtype.Time
		if err := hourRows.Scan(&h.ID, &h.DayOfWeek, &h.IsClosed, &openTime, &closeTime); err != nil {
			return nil, fmt.Errorf("scan operating hour: %w", err)
		}
		h.OpenTime = formatTime(openTime)
		h.CloseTime = formatTime(closeTime)
		d.Shop.OperatingHours = append(d.Shop.OperatingHours, h)
	}
	if err := hourRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate operating hours: %w", err)
	}

	d.Shop.Categories = []CategoryEntry{}
	catRows, err := r.pool.Query(ctx, `
		SELECT c.id, c.name
		FROM shop_categories sc
		JOIN categories c ON c.id = sc.category_id
		WHERE sc.shop_id = $1
		ORDER BY c.name
	`, d.Shop.ID)
	if err != nil {
		return nil, fmt.Errorf("query categories: %w", err)
	}
	defer catRows.Close()
	for catRows.Next() {
		var cat CategoryEntry
		if err := catRows.Scan(&cat.ID, &cat.Name); err != nil {
			return nil, fmt.Errorf("scan category: %w", err)
		}
		d.Shop.Categories = append(d.Shop.Categories, cat)
	}
	if err := catRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate categories: %w", err)
	}

	return &d, nil
}

func (r *repository) ApproveRegistration(ctx context.Context, input ReviewInput) (*ReviewNotifyData, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	var shopID, submitterID uuid.UUID
	err = tx.QueryRow(ctx, `
		UPDATE shop_registrations
		SET status          = 'approved'::registration_status,
		    reviewer_id     = $2,
		    rejection_reason = NULL,
		    reviewed_at     = NOW()
		WHERE id = $1 AND status = 'pending'::registration_status
		RETURNING shop_id, submitter_id
	`, input.RegistrationID, input.ReviewerID).Scan(&shopID, &submitterID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, r.classifyMissing(ctx, input.RegistrationID)
		}
		return nil, fmt.Errorf("approve registration: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE shops SET status = 'approved'::shop_status, updated_at = NOW() WHERE id = $1
	`, shopID); err != nil {
		return nil, fmt.Errorf("update shop status: %w", err)
	}

	data, err := r.buildNotifyData(ctx, tx, submitterID, shopID, input.RegistrationID)
	if err != nil {
		return nil, err
	}

	q := sqlc.New(tx)
	metadata := []byte(fmt.Sprintf(`{"registration_id":%q,"shop_name":%q}`, input.RegistrationID, data.ShopName))
	if _, err := q.CreateNotification(ctx, sqlc.CreateNotificationParams{
		UserID:   data.OwnerID,
		Type:     "shop_registration_approved",
		Title:    "Shop Registration Approved",
		Body:     fmt.Sprintf("Your shop '%s' has been approved! You can now start accepting bookings.", data.ShopName),
		Metadata: metadata,
	}); err != nil {
		return nil, fmt.Errorf("create owner notification: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}
	return data, nil
}

func (r *repository) RejectRegistration(ctx context.Context, input ReviewInput) (*ReviewNotifyData, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx)

	var shopID, submitterID uuid.UUID
	err = tx.QueryRow(ctx, `
		UPDATE shop_registrations
		SET status           = 'rejected'::registration_status,
		    reviewer_id      = $2,
		    rejection_reason = $3,
		    reviewed_at      = NOW()
		WHERE id = $1 AND status = 'pending'::registration_status
		RETURNING shop_id, submitter_id
	`, input.RegistrationID, input.ReviewerID, input.Reason).Scan(&shopID, &submitterID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, r.classifyMissing(ctx, input.RegistrationID)
		}
		return nil, fmt.Errorf("reject registration: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE shops SET status = 'rejected'::shop_status, updated_at = NOW() WHERE id = $1
	`, shopID); err != nil {
		return nil, fmt.Errorf("update shop status: %w", err)
	}

	data, err := r.buildNotifyData(ctx, tx, submitterID, shopID, input.RegistrationID)
	if err != nil {
		return nil, err
	}

	q := sqlc.New(tx)
	metadata := []byte(fmt.Sprintf(`{"registration_id":%q,"shop_name":%q}`, input.RegistrationID, data.ShopName))
	if _, err := q.CreateNotification(ctx, sqlc.CreateNotificationParams{
		UserID:   data.OwnerID,
		Type:     "shop_registration_rejected",
		Title:    "Shop Registration Not Approved",
		Body:     fmt.Sprintf("Your shop '%s' registration was not approved. Reason: %s", data.ShopName, input.Reason),
		Metadata: metadata,
	}); err != nil {
		return nil, fmt.Errorf("create owner notification: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}
	return data, nil
}

// buildNotifyData fetches owner info and shop name inside an open transaction.
func (r *repository) buildNotifyData(
	ctx context.Context,
	tx pgx.Tx,
	submitterID, shopID, registrationID uuid.UUID,
) (*ReviewNotifyData, error) {
	data := &ReviewNotifyData{RegistrationID: registrationID}
	var ownerEmail pgtype.Text
	if err := tx.QueryRow(ctx, `
		SELECT u.id, u.full_name, u.email, s.name
		FROM users u, shops s
		WHERE u.id = $1 AND s.id = $2
	`, submitterID, shopID).Scan(&data.OwnerID, &data.OwnerName, &ownerEmail, &data.ShopName); err != nil {
		return nil, fmt.Errorf("get owner and shop: %w", err)
	}
	data.OwnerEmail = ownerEmail.String
	return data, nil
}

func formatTime(t pgtype.Time) string {
	if !t.Valid {
		return ""
	}
	totalSeconds := t.Microseconds / 1_000_000
	h := totalSeconds / 3600
	m := (totalSeconds % 3600) / 60
	return fmt.Sprintf("%02d:%02d", h, m)
}

// classifyMissing distinguishes "not found" from "not pending" after an UPDATE returns 0 rows.
func (r *repository) classifyMissing(ctx context.Context, registrationID uuid.UUID) error {
	var exists bool
	_ = r.pool.QueryRow(ctx,
		"SELECT EXISTS(SELECT 1 FROM shop_registrations WHERE id = $1)", registrationID,
	).Scan(&exists)
	if !exists {
		return ErrRegistrationNotFound
	}
	return ErrRegistrationNotPending
}
