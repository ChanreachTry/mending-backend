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
	q := sqlc.New(r.pool)

	total, err := q.CountShopRegistrations(ctx, status)
	if err != nil {
		return nil, 0, fmt.Errorf("count registrations: %w", err)
	}

	rows, err := q.ListShopRegistrations(ctx, sqlc.ListShopRegistrationsParams{
		Status: status,
		Lim:    int32(limit),
		Off:    int32(offset),
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list registrations: %w", err)
	}

	items := make([]RegistrationListItem, 0, len(rows))
	for _, row := range rows {
		item := RegistrationListItem{
			RegistrationID:       row.ID,
			Status:               row.Status,
			SubmittedAt:          row.SubmittedAt,
			ShopID:               row.ShopID,
			ShopName:             row.ShopName,
			OwnerID:              row.OwnerID,
			OwnerFullName:        row.OwnerFullName,
			OwnerEmail:           row.OwnerEmail,
			OwnerProfileImageURL: row.OwnerProfileImageUrl,
		}
		if row.ReviewedAt.Valid {
			t := row.ReviewedAt.Time.UTC()
			item.ReviewedAt = &t
		}
		items = append(items, item)
	}
	return items, total, nil
}

func (r *repository) GetRegistrationDetail(ctx context.Context, registrationID uuid.UUID) (*RegistrationDetail, error) {
	q := sqlc.New(r.pool)

	row, err := q.GetShopRegistrationDetail(ctx, registrationID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrRegistrationNotFound
		}
		return nil, fmt.Errorf("get registration detail: %w", err)
	}

	d := &RegistrationDetail{
		RegistrationID:  row.ID,
		Status:          row.Status,
		RejectionReason: row.RejectionReason,
		SubmittedAt:     row.SubmittedAt,
		Shop: ShopInfo{
			ID:              row.ShopID,
			Name:            row.ShopName,
			Status:          row.ShopStatus,
			Description:     row.ShopDescription,
			AddressLine:     row.AddressLine,
			Latitude:        row.Latitude,
			Longitude:       row.Longitude,
			ServiceMode:     row.ServiceMode,
			ProfileImageURL: row.ShopProfileImageUrl,
			CoverImageURL:   row.ShopCoverImageUrl,
			CreatedAt:       row.ShopCreatedAt,
			Contacts:        []ContactEntry{},
			OperatingHours:  []OperatingHourEntry{},
			Categories:      []CategoryEntry{},
		},
		Owner: OwnerInfo{
			ID:              row.OwnerID,
			FullName:        row.OwnerFullName,
			Email:           row.OwnerEmail,
			PhoneNumber:     row.OwnerPhoneNumber,
			ProfileImageURL: row.OwnerProfileImageUrl,
		},
	}
	if row.ReviewedAt.Valid {
		t := row.ReviewedAt.Time.UTC()
		d.ReviewedAt = &t
	}

	contactRows, err := q.ListShopContacts(ctx, d.Shop.ID)
	if err != nil {
		return nil, fmt.Errorf("query contacts: %w", err)
	}
	for _, c := range contactRows {
		d.Shop.Contacts = append(d.Shop.Contacts, ContactEntry{
			ID:        c.ID,
			Type:      c.Type,
			Label:     c.Label,
			Value:     c.Value,
			SortOrder: c.SortOrder,
		})
	}

	hourRows, err := q.ListShopOperatingHours(ctx, d.Shop.ID)
	if err != nil {
		return nil, fmt.Errorf("query operating hours: %w", err)
	}
	for _, h := range hourRows {
		d.Shop.OperatingHours = append(d.Shop.OperatingHours, OperatingHourEntry{
			ID:        h.ID,
			DayOfWeek: h.DayOfWeek,
			IsClosed:  h.IsClosed,
			OpenTime:  formatTime(h.OpenTime),
			CloseTime: formatTime(h.CloseTime),
		})
	}

	catRows, err := q.GetShopCategories(ctx, d.Shop.ID)
	if err != nil {
		return nil, fmt.Errorf("query categories: %w", err)
	}
	for _, c := range catRows {
		d.Shop.Categories = append(d.Shop.Categories, CategoryEntry{ID: c.ID, Name: c.Name})
	}

	return d, nil
}

func (r *repository) ApproveRegistration(ctx context.Context, input ReviewInput) (*ReviewNotifyData, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	q := sqlc.New(tx)

	result, err := q.ApproveShopRegistration(ctx, sqlc.ApproveShopRegistrationParams{
		ID:         input.RegistrationID,
		ReviewerID: pgtype.UUID{Bytes: input.ReviewerID, Valid: true},
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, r.classifyMissing(ctx, input.RegistrationID)
		}
		return nil, fmt.Errorf("approve registration: %w", err)
	}

	if err := q.SetShopStatus(ctx, sqlc.SetShopStatusParams{
		ID:     result.ShopID,
		Status: sqlc.ShopStatusApproved,
	}); err != nil {
		return nil, fmt.Errorf("update shop status: %w", err)
	}

	data, err := r.buildNotifyData(ctx, q, result.SubmitterID, result.ShopID, input.RegistrationID)
	if err != nil {
		return nil, err
	}

	metadata := []byte(fmt.Sprintf(`{"registration_id":%q,"shop_name":%q}`, input.RegistrationID, data.ShopName))
	if _, err := q.CreateNotification(ctx, sqlc.CreateNotificationParams{
		UserID:   data.OwnerID,
		Role:     "shop_owner",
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
	defer tx.Rollback(ctx) //nolint:errcheck
	q := sqlc.New(tx)

	result, err := q.RejectShopRegistration(ctx, sqlc.RejectShopRegistrationParams{
		ID:              input.RegistrationID,
		ReviewerID:      pgtype.UUID{Bytes: input.ReviewerID, Valid: true},
		RejectionReason: pgtype.Text{String: input.Reason, Valid: true},
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, r.classifyMissing(ctx, input.RegistrationID)
		}
		return nil, fmt.Errorf("reject registration: %w", err)
	}

	if err := q.SetShopStatus(ctx, sqlc.SetShopStatusParams{
		ID:     result.ShopID,
		Status: sqlc.ShopStatusRejected,
	}); err != nil {
		return nil, fmt.Errorf("update shop status: %w", err)
	}

	data, err := r.buildNotifyData(ctx, q, result.SubmitterID, result.ShopID, input.RegistrationID)
	if err != nil {
		return nil, err
	}

	metadata := []byte(fmt.Sprintf(`{"registration_id":%q,"shop_name":%q}`, input.RegistrationID, data.ShopName))
	if _, err := q.CreateNotification(ctx, sqlc.CreateNotificationParams{
		UserID:   data.OwnerID,
		Role:     "shop_owner",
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

func (r *repository) buildNotifyData(
	ctx context.Context,
	q *sqlc.Queries,
	submitterID, shopID, registrationID uuid.UUID,
) (*ReviewNotifyData, error) {
	row, err := q.GetOwnerAndShopName(ctx, sqlc.GetOwnerAndShopNameParams{
		OwnerID: submitterID,
		ShopID:  shopID,
	})
	if err != nil {
		return nil, fmt.Errorf("get owner and shop: %w", err)
	}
	return &ReviewNotifyData{
		RegistrationID: registrationID,
		OwnerID:        row.ID,
		OwnerName:      row.FullName,
		OwnerEmail:     row.Email,
		ShopName:       row.ShopName,
	}, nil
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

func (r *repository) classifyMissing(ctx context.Context, registrationID uuid.UUID) error {
	exists, _ := sqlc.New(r.pool).ShopRegistrationExists(ctx, registrationID)
	if !exists {
		return ErrRegistrationNotFound
	}
	return ErrRegistrationNotPending
}
