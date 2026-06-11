package shop

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ChanreachTry/mending-backend/internal/db/sqlc"
)

type Repository interface {
	GetUserByID(ctx context.Context, id uuid.UUID) (sqlc.User, error)
	GetOwnerShopState(ctx context.Context, ownerID uuid.UUID) (OwnerShopState, error)
	GetMyShop(ctx context.Context, ownerID uuid.UUID) (*MyShop, error)
	GetMyRegistration(ctx context.Context, ownerID uuid.UUID) (*MyRegistration, error)
	GetShopProfile(ctx context.Context, ownerID uuid.UUID) (*ShopProfile, error)
	RegisterShop(ctx context.Context, input RegisterShopInput) (RegistrationResult, error)
	ReRegisterShop(ctx context.Context, shopID, userID uuid.UUID) (RegistrationResult, error)
	UpdateShopProfile(ctx context.Context, input UpdateShopInput) error
	ListCategories(ctx context.Context) ([]Category, error)

	// customer-facing
	GetPublicShopProfile(ctx context.Context, shopID uuid.UUID) (*ShopProfile, error)
	DiscoverShops(ctx context.Context) ([]ShopSummaryItem, error)

	// service management
	CreateService(ctx context.Context, input CreateServiceInput) (*ServiceItem, error)
	GetService(ctx context.Context, serviceID, shopID uuid.UUID) (*ServiceItem, error)
	ListShopServices(ctx context.Context, shopID uuid.UUID) ([]ServiceItem, error)
	UpdateService(ctx context.Context, input UpdateServiceInput) error
	DeleteService(ctx context.Context, serviceID, shopID uuid.UUID) error
}

type repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return &repository{pool: pool}
}

func (r *repository) GetUserByID(ctx context.Context, id uuid.UUID) (sqlc.User, error) {
	return sqlc.New(r.pool).GetUserByID(ctx, id)
}

func (r *repository) GetOwnerShopState(ctx context.Context, ownerID uuid.UUID) (OwnerShopState, error) {
	var state OwnerShopState
	err := r.pool.QueryRow(ctx,
		"SELECT id, status::text FROM shops WHERE owner_id = $1",
		ownerID,
	).Scan(&state.ShopID, &state.ShopStatus)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return OwnerShopState{HasShop: false}, nil
		}
		return OwnerShopState{}, fmt.Errorf("get owner shop state: %w", err)
	}
	state.HasShop = true
	return state, nil
}

func (r *repository) GetMyShop(ctx context.Context, ownerID uuid.UUID) (*MyShop, error) {
	var s MyShop
	err := r.pool.QueryRow(ctx, `
		SELECT s.id, s.name, s.status::text, sr.id, sr.status::text
		FROM shops s
		JOIN shop_registrations sr ON sr.shop_id = s.id
		WHERE s.owner_id = $1
		ORDER BY sr.submitted_at DESC
		LIMIT 1
	`, ownerID).Scan(&s.ID, &s.Name, &s.Status, &s.RegistrationID, &s.RegistrationStatus)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *repository) GetMyRegistration(ctx context.Context, ownerID uuid.UUID) (*MyRegistration, error) {
	var m MyRegistration
	var reviewedAt pgtype.Timestamptz
	err := r.pool.QueryRow(ctx, `
		SELECT
			s.id, s.name, s.status::text,
			COALESCE(s.description, ''), s.address_line, s.service_mode::text,
			COALESCE(s.profile_image_url, ''), COALESCE(s.cover_image_url, ''),
			sr.id, sr.status::text, COALESCE(sr.rejection_reason, ''),
			sr.submitted_at, sr.reviewed_at
		FROM shops s
		JOIN shop_registrations sr ON sr.shop_id = s.id
		WHERE s.owner_id = $1
		ORDER BY sr.submitted_at DESC
		LIMIT 1
	`, ownerID).Scan(
		&m.ShopID, &m.ShopName, &m.ShopStatus,
		&m.Description, &m.AddressLine, &m.ServiceMode,
		&m.ProfileImageURL, &m.CoverImageURL,
		&m.RegistrationID, &m.RegistrationStatus, &m.RejectionReason,
		&m.SubmittedAt, &reviewedAt,
	)
	if err != nil {
		return nil, err
	}
	if reviewedAt.Valid {
		t := reviewedAt.Time.UTC()
		m.ReviewedAt = &t
	}
	return &m, nil
}

func (r *repository) GetShopProfile(ctx context.Context, ownerID uuid.UUID) (*ShopProfile, error) {
	var p ShopProfile
	err := r.pool.QueryRow(ctx, `
		SELECT
			s.id, s.name, s.status::text,
			COALESCE(s.description, ''), s.address_line,
			COALESCE(ST_X(s.location::geometry), 0)::float8,
			COALESCE(ST_Y(s.location::geometry), 0)::float8,
			s.service_mode::text,
			COALESCE(s.profile_image_url, ''), COALESCE(s.cover_image_url, ''),
			s.average_rating::float8, s.review_count, s.created_at, s.updated_at
		FROM shops s
		WHERE s.owner_id = $1
	`, ownerID).Scan(
		&p.ID, &p.Name, &p.Status,
		&p.Description, &p.AddressLine,
		&p.Longitude, &p.Latitude,
		&p.ServiceMode,
		&p.ProfileImageURL, &p.CoverImageURL,
		&p.AverageRating, &p.ReviewCount, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}

	// Contacts
	p.Contacts = []ContactInfo{}
	contactRows, err := r.pool.Query(ctx, `
		SELECT id, type::text, COALESCE(label, ''), value, sort_order
		FROM shop_contacts WHERE shop_id = $1 ORDER BY sort_order
	`, p.ID)
	if err != nil {
		return nil, fmt.Errorf("query contacts: %w", err)
	}
	defer contactRows.Close()
	for contactRows.Next() {
		var c ContactInfo
		if err := contactRows.Scan(&c.ID, &c.Type, &c.Label, &c.Value, &c.SortOrder); err != nil {
			return nil, fmt.Errorf("scan contact: %w", err)
		}
		p.Contacts = append(p.Contacts, c)
	}
	if err := contactRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate contacts: %w", err)
	}

	// Operating hours
	p.OperatingHours = []OperatingHourInfo{}
	hourRows, err := r.pool.Query(ctx, `
		SELECT id, day_of_week, open_time, close_time, is_closed
		FROM shop_operating_hours WHERE shop_id = $1 ORDER BY day_of_week
	`, p.ID)
	if err != nil {
		return nil, fmt.Errorf("query operating hours: %w", err)
	}
	defer hourRows.Close()
	for hourRows.Next() {
		var h OperatingHourInfo
		var openTime, closeTime pgtype.Time
		if err := hourRows.Scan(&h.ID, &h.DayOfWeek, &openTime, &closeTime, &h.IsClosed); err != nil {
			return nil, fmt.Errorf("scan operating hour: %w", err)
		}
		h.OpenTime = formatTime(openTime)
		h.CloseTime = formatTime(closeTime)
		p.OperatingHours = append(p.OperatingHours, h)
	}
	if err := hourRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate operating hours: %w", err)
	}

	// Categories
	p.Categories = []Category{}
	catRows, err := r.pool.Query(ctx, `
		SELECT c.id, c.name
		FROM shop_categories sc
		JOIN categories c ON c.id = sc.category_id
		WHERE sc.shop_id = $1
		ORDER BY c.name
	`, p.ID)
	if err != nil {
		return nil, fmt.Errorf("query categories: %w", err)
	}
	defer catRows.Close()
	for catRows.Next() {
		var cat Category
		if err := catRows.Scan(&cat.ID, &cat.Name); err != nil {
			return nil, fmt.Errorf("scan category: %w", err)
		}
		p.Categories = append(p.Categories, cat)
	}
	if err := catRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate categories: %w", err)
	}

	return &p, nil
}

func (r *repository) GetPublicShopProfile(ctx context.Context, shopID uuid.UUID) (*ShopProfile, error) {
	var p ShopProfile
	err := r.pool.QueryRow(ctx, `
		SELECT
			s.id, s.name, s.status::text,
			COALESCE(s.description, ''), s.address_line,
			COALESCE(ST_X(s.location::geometry), 0)::float8,
			COALESCE(ST_Y(s.location::geometry), 0)::float8,
			s.service_mode::text,
			COALESCE(s.profile_image_url, ''), COALESCE(s.cover_image_url, ''),
			s.average_rating::float8, s.review_count, s.created_at, s.updated_at
		FROM shops s
		WHERE s.id = $1 AND s.status = 'approved'
	`, shopID).Scan(
		&p.ID, &p.Name, &p.Status,
		&p.Description, &p.AddressLine,
		&p.Longitude, &p.Latitude,
		&p.ServiceMode,
		&p.ProfileImageURL, &p.CoverImageURL,
		&p.AverageRating, &p.ReviewCount, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}

	p.Contacts = []ContactInfo{}
	contactRows, err := r.pool.Query(ctx, `
		SELECT id, type::text, COALESCE(label, ''), value, sort_order
		FROM shop_contacts WHERE shop_id = $1 ORDER BY sort_order
	`, p.ID)
	if err != nil {
		return nil, fmt.Errorf("query contacts: %w", err)
	}
	defer contactRows.Close()
	for contactRows.Next() {
		var c ContactInfo
		if err := contactRows.Scan(&c.ID, &c.Type, &c.Label, &c.Value, &c.SortOrder); err != nil {
			return nil, fmt.Errorf("scan contact: %w", err)
		}
		p.Contacts = append(p.Contacts, c)
	}
	if err := contactRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate contacts: %w", err)
	}

	p.OperatingHours = []OperatingHourInfo{}
	hourRows, err := r.pool.Query(ctx, `
		SELECT id, day_of_week, open_time, close_time, is_closed
		FROM shop_operating_hours WHERE shop_id = $1 ORDER BY day_of_week
	`, p.ID)
	if err != nil {
		return nil, fmt.Errorf("query operating hours: %w", err)
	}
	defer hourRows.Close()
	for hourRows.Next() {
		var h OperatingHourInfo
		var openTime, closeTime pgtype.Time
		if err := hourRows.Scan(&h.ID, &h.DayOfWeek, &openTime, &closeTime, &h.IsClosed); err != nil {
			return nil, fmt.Errorf("scan operating hour: %w", err)
		}
		h.OpenTime = formatTime(openTime)
		h.CloseTime = formatTime(closeTime)
		p.OperatingHours = append(p.OperatingHours, h)
	}
	if err := hourRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate operating hours: %w", err)
	}

	p.Categories = []Category{}
	catRows, err := r.pool.Query(ctx, `
		SELECT c.id, c.name
		FROM shop_categories sc
		JOIN categories c ON c.id = sc.category_id
		WHERE sc.shop_id = $1
		ORDER BY c.name
	`, p.ID)
	if err != nil {
		return nil, fmt.Errorf("query categories: %w", err)
	}
	defer catRows.Close()
	for catRows.Next() {
		var cat Category
		if err := catRows.Scan(&cat.ID, &cat.Name); err != nil {
			return nil, fmt.Errorf("scan category: %w", err)
		}
		p.Categories = append(p.Categories, cat)
	}
	if err := catRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate categories: %w", err)
	}

	return &p, nil
}

func (r *repository) UpdateShopProfile(ctx context.Context, input UpdateShopInput) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	var shopID uuid.UUID
	err = tx.QueryRow(ctx, `
		UPDATE shops SET
			name              = CASE WHEN $2 <> '' THEN $2             ELSE name              END,
			description       = CASE WHEN $3 <> '' THEN $3             ELSE description       END,
			address_line      = CASE WHEN $4 <> '' THEN $4             ELSE address_line       END,
			location          = CASE WHEN $4 <> '' THEN ST_SetSRID(ST_MakePoint($5::float8, $6::float8), 4326)
			                                        ELSE location                              END,
			service_mode      = CASE WHEN $7 <> '' THEN $7::service_mode ELSE service_mode    END,
			profile_image_url = CASE WHEN $8 <> '' THEN $8             ELSE profile_image_url END,
			cover_image_url   = CASE WHEN $9 <> '' THEN $9             ELSE cover_image_url   END,
			updated_at        = NOW()
		WHERE owner_id = $1
		RETURNING id
	`, input.UserID,
		input.Name, input.Description,
		input.AddressLine, input.Longitude, input.Latitude,
		input.ServiceMode,
		input.ProfileImageURL, input.CoverImageURL,
	).Scan(&shopID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrShopNotFound
		}
		return fmt.Errorf("update shop: %w", err)
	}

	q := sqlc.New(tx)

	if input.Contacts != nil {
		if _, err := tx.Exec(ctx, "DELETE FROM shop_contacts WHERE shop_id = $1", shopID); err != nil {
			return fmt.Errorf("delete contacts: %w", err)
		}
		for _, c := range *input.Contacts {
			if err := q.CreateShopContact(ctx, sqlc.CreateShopContactParams{
				ShopID:      shopID,
				ContactType: sqlc.ContactType(c.Type),
				Label:       toNullText(c.Label),
				Value:       c.Value,
				SortOrder:   c.SortOrder,
			}); err != nil {
				return fmt.Errorf("create contact: %w", err)
			}
		}
	}

	if input.OperatingHours != nil {
		if _, err := tx.Exec(ctx, "DELETE FROM shop_operating_hours WHERE shop_id = $1", shopID); err != nil {
			return fmt.Errorf("delete operating hours: %w", err)
		}
		for _, oh := range *input.OperatingHours {
			var openTime, closeTime pgtype.Time
			if !oh.IsClosed {
				openTime, err = parseTime(oh.OpenTime)
				if err != nil {
					return fmt.Errorf("open_time day %d: %w", oh.DayOfWeek, err)
				}
				closeTime, err = parseTime(oh.CloseTime)
				if err != nil {
					return fmt.Errorf("close_time day %d: %w", oh.DayOfWeek, err)
				}
			}
			if err := q.CreateShopOperatingHour(ctx, sqlc.CreateShopOperatingHourParams{
				ShopID:    shopID,
				DayOfWeek: oh.DayOfWeek,
				OpenTime:  openTime,
				CloseTime: closeTime,
				IsClosed:  oh.IsClosed,
			}); err != nil {
				return fmt.Errorf("create operating hour: %w", err)
			}
		}
	}

	if input.CategoryIDs != nil {
		if _, err := tx.Exec(ctx, "DELETE FROM shop_categories WHERE shop_id = $1", shopID); err != nil {
			return fmt.Errorf("delete categories: %w", err)
		}
		for _, catID := range *input.CategoryIDs {
			if err := q.CreateShopCategory(ctx, sqlc.CreateShopCategoryParams{
				ShopID:     shopID,
				CategoryID: catID,
			}); err != nil {
				var pgErr *pgconn.PgError
				if errors.As(err, &pgErr) && pgErr.Code == "23503" {
					return ErrCategoryNotFound
				}
				return fmt.Errorf("create category: %w", err)
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

// formatTime converts a pgtype.Time (microseconds since midnight) to "HH:MM".
func formatTime(t pgtype.Time) string {
	if !t.Valid {
		return ""
	}
	s := t.Microseconds / 1_000_000
	return fmt.Sprintf("%02d:%02d", s/3600, (s%3600)/60)
}

func (r *repository) ListCategories(ctx context.Context) ([]Category, error) {
	rows, err := sqlc.New(r.pool).ListCategories(ctx)
	if err != nil {
		return nil, err
	}
	cats := make([]Category, len(rows))
	for i, row := range rows {
		cats[i] = Category{ID: row.ID, Name: row.Name}
	}
	return cats, nil
}

func (r *repository) RegisterShop(ctx context.Context, input RegisterShopInput) (RegistrationResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return RegistrationResult{}, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	q := sqlc.New(tx)

	// 1. Complete user profile (sets is_profile_complete = TRUE atomically)
	if _, err := q.CompleteUserProfile(ctx, sqlc.CompleteUserProfileParams{
		ID:              input.UserID,
		FullName:        strings.TrimSpace(input.FullName),
		PhoneNumber:     toNullText(input.PhoneNumber),
		ProfileImageUrl: toNullText(input.ProfileImageURL),
	}); err != nil {
		return RegistrationResult{}, fmt.Errorf("complete user profile: %w", err)
	}

	// 2. Create shop
	shopID, err := q.CreateShop(ctx, sqlc.CreateShopParams{
		OwnerID:         input.UserID,
		Name:            input.ShopName,
		Description:     toNullText(input.Description),
		ProfileImageUrl: toNullText(input.ShopProfileImageURL),
		CoverImageUrl:   toNullText(input.CoverImageURL),
		AddressLine:     input.AddressLine,
		Longitude:       input.Longitude,
		Latitude:        input.Latitude,
		ServiceMode:     sqlc.ServiceMode(input.ServiceMode),
	})
	if err != nil {
		return RegistrationResult{}, fmt.Errorf("create shop: %w", err)
	}

	// 3. Create contacts
	for _, contact := range input.Contacts {
		if err := q.CreateShopContact(ctx, sqlc.CreateShopContactParams{
			ShopID:      shopID,
			ContactType: sqlc.ContactType(contact.Type),
			Label:       toNullText(contact.Label),
			Value:       contact.Value,
			SortOrder:   contact.SortOrder,
		}); err != nil {
			return RegistrationResult{}, fmt.Errorf("create shop contact: %w", err)
		}
	}

	// 4. Create categories
	for _, catID := range input.CategoryIDs {
		if err := q.CreateShopCategory(ctx, sqlc.CreateShopCategoryParams{
			ShopID:     shopID,
			CategoryID: catID,
		}); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23503" {
				return RegistrationResult{}, ErrCategoryNotFound
			}
			return RegistrationResult{}, fmt.Errorf("create shop category: %w", err)
		}
	}

	// 5. Create operating hours
	for _, oh := range input.OperatingHours {
		var openTime, closeTime pgtype.Time
		if !oh.IsClosed {
			openTime, err = parseTime(oh.OpenTime)
			if err != nil {
				return RegistrationResult{}, fmt.Errorf("open_time day %d: %w", oh.DayOfWeek, err)
			}
			closeTime, err = parseTime(oh.CloseTime)
			if err != nil {
				return RegistrationResult{}, fmt.Errorf("close_time day %d: %w", oh.DayOfWeek, err)
			}
		}
		if err := q.CreateShopOperatingHour(ctx, sqlc.CreateShopOperatingHourParams{
			ShopID:    shopID,
			DayOfWeek: oh.DayOfWeek,
			OpenTime:  openTime,
			CloseTime: closeTime,
			IsClosed:  oh.IsClosed,
		}); err != nil {
			return RegistrationResult{}, fmt.Errorf("create operating hour: %w", err)
		}
	}

	result, err := r.submitRegistration(ctx, tx, q, shopID, input.UserID, input.ShopName, false)
	if err != nil {
		return RegistrationResult{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return RegistrationResult{}, fmt.Errorf("commit tx: %w", err)
	}
	return result, nil
}

// ReRegisterShop creates a new shop_registration for an existing rejected shop.
// It resets the shop status to pending so admins see it as a new submission.
func (r *repository) ReRegisterShop(ctx context.Context, shopID, userID uuid.UUID) (RegistrationResult, error) {
	var shopName string
	if err := r.pool.QueryRow(ctx,
		"SELECT name FROM shops WHERE id = $1", shopID,
	).Scan(&shopName); err != nil {
		return RegistrationResult{}, fmt.Errorf("get shop name: %w", err)
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return RegistrationResult{}, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	q := sqlc.New(tx)

	if _, err := tx.Exec(ctx,
		"UPDATE shops SET status = 'pending', updated_at = NOW() WHERE id = $1", shopID,
	); err != nil {
		return RegistrationResult{}, fmt.Errorf("reset shop status: %w", err)
	}

	result, err := r.submitRegistration(ctx, tx, q, shopID, userID, shopName, true)
	if err != nil {
		return RegistrationResult{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return RegistrationResult{}, fmt.Errorf("commit tx: %w", err)
	}
	return result, nil
}

// submitRegistration inserts a shop_registration row and per-admin notifications inside an open tx.
func (r *repository) submitRegistration(
	ctx context.Context,
	tx pgx.Tx,
	q *sqlc.Queries,
	shopID, userID uuid.UUID,
	shopName string,
	resubmission bool,
) (RegistrationResult, error) {
	reg, err := q.CreateShopRegistration(ctx, sqlc.CreateShopRegistrationParams{
		ShopID:      shopID,
		SubmitterID: userID,
	})
	if err != nil {
		return RegistrationResult{}, fmt.Errorf("create shop registration: %w", err)
	}

	admins, err := q.GetAdminUsers(ctx)
	if err != nil {
		return RegistrationResult{}, fmt.Errorf("get admin users: %w", err)
	}

	verb := "submitted"
	if resubmission {
		verb = "re-submitted"
	}
	notifTitle := "New Shop Registration"
	notifBody := fmt.Sprintf("'%s' has %s a registration request.", shopName, verb)
	metadata := []byte(fmt.Sprintf(`{"shop_id":%q,"registration_id":%q}`, shopID, reg.ID))

	for _, admin := range admins {
		if _, err := q.CreateNotification(ctx, sqlc.CreateNotificationParams{
			UserID:   admin.ID,
			Type:     "shop_registration",
			Title:    notifTitle,
			Body:     notifBody,
			Metadata: metadata,
		}); err != nil {
			return RegistrationResult{}, fmt.Errorf("create admin notification: %w", err)
		}
	}

	adminUsers := make([]AdminUser, len(admins))
	for i, a := range admins {
		adminUsers[i] = AdminUser{ID: a.ID, Email: a.Email.String}
	}

	return RegistrationResult{
		ShopID:         shopID,
		RegistrationID: reg.ID,
		ShopName:       shopName,
		AdminUsers:     adminUsers,
	}, nil
}

func (r *repository) CreateService(ctx context.Context, input CreateServiceInput) (*ServiceItem, error) {
	q := sqlc.New(r.pool)
	row, err := q.CreateService(ctx, sqlc.CreateServiceParams{
		ShopID:            input.ShopID,
		CategoryID:        input.CategoryID,
		Name:              input.Name,
		Description:       toNullText(input.Description),
		PricingMode:       sqlc.PricingMode(input.PricingMode),
		MinPrice:          numericFromFloat(input.MinPrice),
		MaxPrice:          numericFromFloatPtr(input.MaxPrice),
		ServiceType:       sqlc.ServiceType(input.ServiceType),
		ServiceMode:       sqlc.ServiceMode(input.ServiceMode),
		EstimatedDuration: input.EstimatedDuration,
	})
	if err != nil {
		return nil, fmt.Errorf("create service: %w", err)
	}
	item := createServiceRowToItem(row)
	return &item, nil
}

func (r *repository) GetService(ctx context.Context, serviceID, shopID uuid.UUID) (*ServiceItem, error) {
	q := sqlc.New(r.pool)
	row, err := q.GetServiceByID(ctx, sqlc.GetServiceByIDParams{
		ID:     serviceID,
		ShopID: shopID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrServiceNotFound
		}
		return nil, fmt.Errorf("get service: %w", err)
	}
	item := getServiceRowToItem(row)
	return &item, nil
}

func (r *repository) ListShopServices(ctx context.Context, shopID uuid.UUID) ([]ServiceItem, error) {
	q := sqlc.New(r.pool)
	rows, err := q.ListShopServices(ctx, shopID)
	if err != nil {
		return nil, fmt.Errorf("list services: %w", err)
	}
	items := make([]ServiceItem, len(rows))
	for i, row := range rows {
		items[i] = listServiceRowToItem(row)
	}
	return items, nil
}

func (r *repository) UpdateService(ctx context.Context, input UpdateServiceInput) error {
	q := sqlc.New(r.pool)
	n, err := q.UpdateService(ctx, sqlc.UpdateServiceParams{
		ID:                input.ServiceID,
		ShopID:            input.ShopID,
		CategoryID:        input.CategoryID,
		Name:              input.Name,
		Description:       toNullText(input.Description),
		PricingMode:       sqlc.PricingMode(input.PricingMode),
		MinPrice:          numericFromFloat(input.MinPrice),
		MaxPrice:          numericFromFloatPtr(input.MaxPrice),
		ServiceType:       sqlc.ServiceType(input.ServiceType),
		ServiceMode:       sqlc.ServiceMode(input.ServiceMode),
		EstimatedDuration: input.EstimatedDuration,
	})
	if err != nil {
		return fmt.Errorf("update service: %w", err)
	}
	if n == 0 {
		return ErrServiceNotFound
	}
	return nil
}

func (r *repository) DeleteService(ctx context.Context, serviceID, shopID uuid.UUID) error {
	q := sqlc.New(r.pool)
	n, err := q.DeleteService(ctx, sqlc.DeleteServiceParams{
		ID:     serviceID,
		ShopID: shopID,
	})
	if err != nil {
		return fmt.Errorf("delete service: %w", err)
	}
	if n == 0 {
		return ErrServiceNotFound
	}
	return nil
}

func (r *repository) DiscoverShops(ctx context.Context) ([]ShopSummaryItem, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT
			s.id,
			s.name,
			COALESCE(s.profile_image_url, '')          AS profile_image_url,
			s.address_line,
			COALESCE(ST_Y(s.location::geometry), 0)::float8 AS latitude,
			COALESCE(ST_X(s.location::geometry), 0)::float8 AS longitude,
			s.service_mode::text,
			s.average_rating::float8,
			s.review_count,
			MIN(sv.min_price::float8)                  AS price_min,
			MAX(COALESCE(sv.max_price, sv.min_price)::float8) AS price_max
		FROM shops s
		JOIN services sv ON sv.shop_id = s.id
		WHERE s.status = 'approved'
		GROUP BY s.id, s.name, s.profile_image_url, s.address_line, s.location, s.service_mode, s.average_rating, s.review_count
		ORDER BY s.name
		LIMIT 500
	`)
	if err != nil {
		return nil, fmt.Errorf("discover shops: %w", err)
	}
	defer rows.Close()

	var items []ShopSummaryItem
	for rows.Next() {
		var item ShopSummaryItem
		if err := rows.Scan(
			&item.ID,
			&item.Name,
			&item.ProfileImageURL,
			&item.AddressLine,
			&item.Latitude,
			&item.Longitude,
			&item.ServiceMode,
			&item.AverageRating,
			&item.ReviewCount,
			&item.PriceMin,
			&item.PriceMax,
		); err != nil {
			return nil, fmt.Errorf("scan shop: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate shops: %w", err)
	}
	if items == nil {
		items = []ShopSummaryItem{}
	}
	return items, nil
}

func createServiceRowToItem(row sqlc.CreateServiceRow) ServiceItem {
	return ServiceItem{
		ID:                row.ID,
		CategoryID:        row.CategoryID,
		CategoryName:      row.CategoryName,
		Name:              row.Name,
		Description:       row.Description,
		PricingMode:       row.InsertedPricingMode,
		MinPrice:          row.InsertedMinPrice,
		MaxPrice:          numericToFloatPtr(row.MaxPrice),
		ServiceType:       row.InsertedServiceType,
		ServiceMode:       row.InsertedServiceMode,
		EstimatedDuration: row.EstimatedDuration,
		CreatedAt:         row.CreatedAt,
		UpdatedAt:         row.UpdatedAt,
	}
}

func getServiceRowToItem(row sqlc.GetServiceByIDRow) ServiceItem {
	return ServiceItem{
		ID:                row.ID,
		CategoryID:        row.CategoryID,
		CategoryName:      row.CategoryName,
		Name:              row.Name,
		Description:       row.Description,
		PricingMode:       row.SPricingMode,
		MinPrice:          row.SMinPrice,
		MaxPrice:          numericToFloatPtr(row.MaxPrice),
		ServiceType:       row.SServiceType,
		ServiceMode:       row.SServiceMode,
		EstimatedDuration: row.EstimatedDuration,
		CreatedAt:         row.CreatedAt,
		UpdatedAt:         row.UpdatedAt,
	}
}

func listServiceRowToItem(row sqlc.ListShopServicesRow) ServiceItem {
	return ServiceItem{
		ID:                row.ID,
		CategoryID:        row.CategoryID,
		CategoryName:      row.CategoryName,
		Name:              row.Name,
		Description:       row.Description,
		PricingMode:       row.SPricingMode,
		MinPrice:          row.SMinPrice,
		MaxPrice:          numericToFloatPtr(row.MaxPrice),
		ServiceType:       row.SServiceType,
		ServiceMode:       row.SServiceMode,
		EstimatedDuration: row.EstimatedDuration,
		CreatedAt:         row.CreatedAt,
		UpdatedAt:         row.UpdatedAt,
	}
}

func toNullText(s string) pgtype.Text {
	return pgtype.Text{String: s, Valid: s != ""}
}

func parseTime(s string) (pgtype.Time, error) {
	if s == "" {
		return pgtype.Time{Valid: false}, nil
	}
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return pgtype.Time{}, fmt.Errorf("want HH:MM, got %q", s)
	}
	h, err := strconv.Atoi(parts[0])
	if err != nil || h < 0 || h > 23 {
		return pgtype.Time{}, fmt.Errorf("invalid hour in %q", s)
	}
	m, err := strconv.Atoi(parts[1])
	if err != nil || m < 0 || m > 59 {
		return pgtype.Time{}, fmt.Errorf("invalid minute in %q", s)
	}
	return pgtype.Time{Microseconds: int64(h*3600+m*60) * 1_000_000, Valid: true}, nil
}

func numericFromFloat(f float64) pgtype.Numeric {
	var n pgtype.Numeric
	_ = n.Scan(fmt.Sprintf("%f", f))
	return n
}

func numericFromFloatPtr(f *float64) pgtype.Numeric {
	if f == nil {
		return pgtype.Numeric{}
	}
	var n pgtype.Numeric
	_ = n.Scan(fmt.Sprintf("%f", *f))
	return n
}

func numericToFloatPtr(n pgtype.Numeric) *float64 {
	if !n.Valid {
		return nil
	}
	f, err := n.Float64Value()
	if err != nil || !f.Valid {
		return nil
	}
	v := f.Float64
	return &v
}
