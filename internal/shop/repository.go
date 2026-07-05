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
	GetUserByID(ctx context.Context, id uuid.UUID) (OwnerInfo, error)
	GetOwnerShopState(ctx context.Context, ownerID uuid.UUID) (OwnerShopState, error)
	GetMyShop(ctx context.Context, ownerID uuid.UUID) (*MyShop, error)

	RegisterShop(ctx context.Context, input RegisterShopInput, categoryIDs []uuid.UUID) (RegistrationResult, error)
	RetryRegistration(ctx context.Context, input RegisterShopInput, categoryIDs []uuid.UUID) (RegistrationResult, error)
	GetMyRegistration(ctx context.Context, ownerID uuid.UUID) (*MyRegistration, error)

	GetShopProfile(ctx context.Context, ownerID uuid.UUID) (*ShopProfile, error)
	UpdateShopProfile(ctx context.Context, input UpdateShopProfileInput, categoryIDs []uuid.UUID) error

	ListCategories(ctx context.Context) ([]Category, error)

	GetPublicShopProfile(ctx context.Context, shopID uuid.UUID) (*ShopProfile, error)
	ShopHasActiveTechnician(ctx context.Context, shopID uuid.UUID) (bool, error)
	DiscoverShops(ctx context.Context, input DiscoverShopsInput) (*DiscoverShopsResult, error)

	GetShopServiceConstraints(ctx context.Context, shopID uuid.UUID) (ServiceConstraints, error)
	CreateService(ctx context.Context, input CreateServiceInput) (*ServiceItem, error)
	GetService(ctx context.Context, serviceID, shopID uuid.UUID) (*ServiceItem, error)
	ListShopServices(ctx context.Context, shopID uuid.UUID) ([]ServiceItem, error)
	ListServicesForTechnicianBooking(ctx context.Context, technicianUserID, bookingID uuid.UUID) ([]ServiceItem, error)
	UpdateService(ctx context.Context, input UpdateServiceInput) error
	DeleteService(ctx context.Context, serviceID, shopID uuid.UUID) error
}

type repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return &repository{pool: pool}
}

func (r *repository) GetUserByID(ctx context.Context, id uuid.UUID) (OwnerInfo, error) {
	u, err := sqlc.New(r.pool).GetUserByID(ctx, id)
	if err != nil {
		return OwnerInfo{}, err
	}
	return OwnerInfo{
		FullName:        u.FullName,
		ProfileImageURL: u.ProfileImageUrl.String,
	}, nil
}

func (r *repository) GetOwnerShopState(ctx context.Context, ownerID uuid.UUID) (OwnerShopState, error) {
	row, err := sqlc.New(r.pool).GetOwnerShopState(ctx, ownerID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return OwnerShopState{HasShop: false}, nil
		}
		return OwnerShopState{}, fmt.Errorf("get owner shop state: %w", err)
	}
	return OwnerShopState{HasShop: true, ShopID: row.ID, ShopStatus: row.Status}, nil
}

func (r *repository) GetMyShop(ctx context.Context, ownerID uuid.UUID) (*MyShop, error) {
	row, err := sqlc.New(r.pool).GetMyShop(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	return &MyShop{
		ID:                 row.ID,
		Name:               row.Name,
		Status:             row.Status,
		RegistrationID:     row.RegistrationID,
		RegistrationStatus: row.RegistrationStatus,
	}, nil
}

func (r *repository) GetMyRegistration(ctx context.Context, ownerID uuid.UUID) (*MyRegistration, error) {
	row, err := sqlc.New(r.pool).GetMyRegistration(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	m := MyRegistration{
		ShopID:             row.ID,
		ShopName:           row.Name,
		ShopStatus:         row.Status,
		Description:        row.Description,
		AddressLine:        row.AddressLine,
		ServiceMode:        row.ServiceMode,
		ProfileImageURL:    row.ProfileImageUrl,
		CoverImageURL:      row.CoverImageUrl,
		RegistrationID:     row.RegistrationID,
		RegistrationStatus: row.RegistrationStatus,
		RejectionReason:    row.RejectionReason,
		SubmittedAt:        row.SubmittedAt,
	}
	if row.ReviewedAt.Valid {
		t := row.ReviewedAt.Time.UTC()
		m.ReviewedAt = &t
	}
	return &m, nil
}

func (r *repository) GetShopProfile(ctx context.Context, ownerID uuid.UUID) (*ShopProfile, error) {
	row, err := sqlc.New(r.pool).GetShopProfileByOwner(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	p := ShopProfile{
		ID:              row.ID,
		Name:            row.Name,
		Status:          row.Status,
		Description:     row.Description,
		AddressLine:     row.AddressLine,
		Latitude:        row.Latitude,
		Longitude:       row.Longitude,
		ServiceMode:     row.ServiceMode,
		ProfileImageURL: row.ProfileImageUrl,
		CoverImageURL:   row.CoverImageUrl,
		AverageRating:   row.AverageRating,
		ReviewCount:     row.ReviewCount,
		CreatedAt:       row.CreatedAt,
		UpdatedAt:       row.UpdatedAt,
	}
	if err := r.attachShopProfileExtras(ctx, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// ShopHasActiveTechnician reports whether a shop has at least one active
// technician; used to gate booking on the customer-facing shop page.
func (r *repository) ShopHasActiveTechnician(ctx context.Context, shopID uuid.UUID) (bool, error) {
	has, err := sqlc.New(r.pool).ShopHasActiveTechnician(ctx, shopID)
	if err != nil {
		return false, fmt.Errorf("check shop technicians: %w", err)
	}
	return has, nil
}

func (r *repository) GetPublicShopProfile(ctx context.Context, shopID uuid.UUID) (*ShopProfile, error) {
	row, err := sqlc.New(r.pool).GetShopProfileByID(ctx, shopID)
	if err != nil {
		return nil, err
	}
	p := ShopProfile{
		ID:              row.ID,
		Name:            row.Name,
		Status:          row.Status,
		Description:     row.Description,
		AddressLine:     row.AddressLine,
		Latitude:        row.Latitude,
		Longitude:       row.Longitude,
		ServiceMode:     row.ServiceMode,
		ProfileImageURL: row.ProfileImageUrl,
		CoverImageURL:   row.CoverImageUrl,
		AverageRating:   row.AverageRating,
		ReviewCount:     row.ReviewCount,
		CreatedAt:       row.CreatedAt,
		UpdatedAt:       row.UpdatedAt,
	}
	if err := r.attachShopProfileExtras(ctx, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// attachShopProfileExtras loads Contacts, OperatingHours, and Categories for p using p.ID.
func (r *repository) attachShopProfileExtras(ctx context.Context, p *ShopProfile) error {
	q := sqlc.New(r.pool)

	contactRows, err := q.ListShopContacts(ctx, p.ID)
	if err != nil {
		return fmt.Errorf("list contacts: %w", err)
	}
	p.Contacts = make([]ContactInfo, len(contactRows))
	for i, c := range contactRows {
		p.Contacts[i] = ContactInfo{ID: c.ID, Type: c.Type, Label: c.Label, Value: c.Value, SortOrder: c.SortOrder}
	}

	hourRows, err := q.ListShopOperatingHours(ctx, p.ID)
	if err != nil {
		return fmt.Errorf("list operating hours: %w", err)
	}
	p.OperatingHours = make([]OperatingHourInfo, len(hourRows))
	for i, h := range hourRows {
		p.OperatingHours[i] = OperatingHourInfo{
			ID:        h.ID,
			DayOfWeek: h.DayOfWeek,
			IsClosed:  h.IsClosed,
			OpenTime:  formatTime(h.OpenTime),
			CloseTime: formatTime(h.CloseTime),
		}
	}

	catRows, err := q.GetShopCategories(ctx, p.ID)
	if err != nil {
		return fmt.Errorf("list categories: %w", err)
	}
	p.Categories = make([]Category, len(catRows))
	for i, c := range catRows {
		p.Categories[i] = Category{ID: c.ID, Name: c.Name}
	}

	return nil
}

func (r *repository) UpdateShopProfile(ctx context.Context, input UpdateShopProfileInput, categoryIDs []uuid.UUID) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	q := sqlc.New(tx)

	shopID, err := q.PatchShopProfile(ctx, sqlc.PatchShopProfileParams{
		Name:            input.Name,
		Description:     input.Description,
		AddressLine:     input.AddressLine,
		Longitude:       input.Longitude,
		Latitude:        input.Latitude,
		ServiceMode:     input.ServiceMode,
		ProfileImageUrl: input.ProfileImageURL,
		CoverImageUrl:   input.CoverImageURL,
		OwnerID:         input.UserID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrShopNotFound
		}
		return fmt.Errorf("update shop: %w", err)
	}

	if input.Contacts != nil {
		if err := q.DeleteShopContacts(ctx, shopID); err != nil {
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
		if err := q.DeleteShopOperatingHours(ctx, shopID); err != nil {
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

	if categoryIDs != nil {
		if err := q.DeleteShopCategoriesByShop(ctx, shopID); err != nil {
			return fmt.Errorf("delete categories: %w", err)
		}
		for _, catID := range categoryIDs {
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

func (r *repository) RegisterShop(ctx context.Context, input RegisterShopInput, categoryIDs []uuid.UUID) (RegistrationResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return RegistrationResult{}, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	q := sqlc.New(tx)

	if err := q.PatchUserProfile(ctx, sqlc.PatchUserProfileParams{
		ID:              input.UserID,
		FullName:        strings.TrimSpace(input.FullName),
		PhoneNumber:     input.PhoneNumber,
		ProfileImageUrl: input.ProfileImageURL,
	}); err != nil {
		return RegistrationResult{}, fmt.Errorf("update owner profile: %w", err)
	}

	shopID, err := q.CreateShop(ctx, sqlc.CreateShopParams{
		OwnerID:         input.UserID,
		Name:            input.ShopName,
		Description:     input.Description,
		ProfileImageUrl: input.ShopProfileImageURL,
		CoverImageUrl:   input.CoverImageURL,
		AddressLine:     input.AddressLine,
		Longitude:       input.Longitude,
		Latitude:        input.Latitude,
		ServiceMode:     sqlc.ServiceMode(input.ServiceMode),
	})
	if err != nil {
		return RegistrationResult{}, fmt.Errorf("create shop: %w", err)
	}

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

	for _, catID := range categoryIDs {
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

	result, err := r.submitRegistration(ctx, q, shopID, input.UserID, input.ShopName, false)
	if err != nil {
		return RegistrationResult{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return RegistrationResult{}, fmt.Errorf("commit tx: %w", err)
	}
	return result, nil
}

func (r *repository) RetryRegistration(ctx context.Context, input RegisterShopInput, categoryIDs []uuid.UUID) (RegistrationResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return RegistrationResult{}, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	q := sqlc.New(tx)

	shopID, err := q.PatchShopProfile(ctx, sqlc.PatchShopProfileParams{
		Name:            input.ShopName,
		Description:     input.Description,
		AddressLine:     input.AddressLine,
		Longitude:       input.Longitude,
		Latitude:        input.Latitude,
		ServiceMode:     input.ServiceMode,
		ProfileImageUrl: input.ShopProfileImageURL,
		CoverImageUrl:   input.CoverImageURL,
		OwnerID:         input.UserID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return RegistrationResult{}, ErrShopNotFound
		}
		return RegistrationResult{}, fmt.Errorf("update shop: %w", err)
	}

	if err := q.DeleteShopContacts(ctx, shopID); err != nil {
		return RegistrationResult{}, fmt.Errorf("delete contacts: %w", err)
	}
	for _, c := range input.Contacts {
		if err := q.CreateShopContact(ctx, sqlc.CreateShopContactParams{
			ShopID:      shopID,
			ContactType: sqlc.ContactType(c.Type),
			Label:       toNullText(c.Label),
			Value:       c.Value,
			SortOrder:   c.SortOrder,
		}); err != nil {
			return RegistrationResult{}, fmt.Errorf("create contact: %w", err)
		}
	}

	if err := q.DeleteShopOperatingHours(ctx, shopID); err != nil {
		return RegistrationResult{}, fmt.Errorf("delete operating hours: %w", err)
	}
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

	if err := q.DeleteShopCategoriesByShop(ctx, shopID); err != nil {
		return RegistrationResult{}, fmt.Errorf("delete categories: %w", err)
	}
	for _, catID := range categoryIDs {
		if err := q.CreateShopCategory(ctx, sqlc.CreateShopCategoryParams{
			ShopID:     shopID,
			CategoryID: catID,
		}); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23503" {
				return RegistrationResult{}, ErrCategoryNotFound
			}
			return RegistrationResult{}, fmt.Errorf("create category: %w", err)
		}
	}

	if err := q.PatchUserProfile(ctx, sqlc.PatchUserProfileParams{
		FullName:        input.FullName,
		PhoneNumber:     input.PhoneNumber,
		ProfileImageUrl: input.ProfileImageURL,
		ID:              input.UserID,
	}); err != nil {
		return RegistrationResult{}, fmt.Errorf("update owner profile: %w", err)
	}

	if err := q.ResetShopStatusToPending(ctx, shopID); err != nil {
		return RegistrationResult{}, fmt.Errorf("reset shop status: %w", err)
	}

	result, err := r.submitRegistration(ctx, q, shopID, input.UserID, input.ShopName, true)
	if err != nil {
		return RegistrationResult{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return RegistrationResult{}, fmt.Errorf("commit tx: %w", err)
	}
	return result, nil
}

func (r *repository) submitRegistration(ctx context.Context, q *sqlc.Queries, shopID, userID uuid.UUID, shopName string, resubmission bool) (RegistrationResult, error) {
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
			Role:     "admin",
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

func (r *repository) GetShopServiceConstraints(ctx context.Context, shopID uuid.UUID) (ServiceConstraints, error) {
	q := sqlc.New(r.pool)

	serviceMode, err := q.GetShopServiceMode(ctx, shopID)
	if err != nil {
		return ServiceConstraints{}, fmt.Errorf("get shop service mode: %w", err)
	}

	catRows, err := q.GetShopCategories(ctx, shopID)
	if err != nil {
		return ServiceConstraints{}, fmt.Errorf("get shop categories: %w", err)
	}
	categoryIDs := make([]uuid.UUID, len(catRows))
	for i, c := range catRows {
		categoryIDs[i] = c.ID
	}

	return ServiceConstraints{ServiceMode: serviceMode, CategoryIDs: categoryIDs}, nil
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

// ListServicesForTechnicianBooking resolves the shop behind bookingID and
// returns its service catalog, but only if technicianUserID is assigned to
// that booking — lets the technician's invoice editor offer the same
// catalog-driven "Add Service" picker the shop owner uses, scoped to a
// booking the technician actually has access to.
func (r *repository) ListServicesForTechnicianBooking(ctx context.Context, technicianUserID, bookingID uuid.UUID) ([]ServiceItem, error) {
	var shopID uuid.UUID
	err := r.pool.QueryRow(ctx, `
		SELECT b.shop_id
		FROM bookings b
		JOIN booking_assignments ba ON ba.booking_id = b.id
		JOIN technicians t ON t.id = ba.technician_id
		WHERE b.id = $1 AND t.user_id = $2
	`, bookingID, technicianUserID).Scan(&shopID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrShopNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("resolve technician booking shop: %w", err)
	}
	return r.ListShopServices(ctx, shopID)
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

func (r *repository) DiscoverShops(ctx context.Context, input DiscoverShopsInput) (*DiscoverShopsResult, error) {
	categories := input.Categories
	if categories == nil {
		// pgx encodes a nil Go slice as SQL NULL (not an empty array) for an
		// array param. cardinality(NULL::text[]) is itself NULL, so the
		// query's "no category filter" check (cardinality(...) = 0) would
		// evaluate to NULL/false and silently exclude every shop.
		categories = []string{}
	}
	rows, err := sqlc.New(r.pool).DiscoverShops(ctx, sqlc.DiscoverShopsParams{
		Categories:     categories,
		MinRating:      toNullFloat8(input.MinRating),
		PriceMin:       toNullFloat8(input.PriceMin),
		PriceMax:       toNullFloat8(input.PriceMax),
		MaxDistanceKm:  toNullFloat8(input.MaxDistanceKm),
		SortBy:         input.SortBy,
		PageOffset:     int32((input.Page - 1) * input.Limit),
		PageLimit:      int32(input.Limit),
		Lat:            toNullFloat8(input.Lat),
		Lng:            toNullFloat8(input.Lng),
		ExcludeOwnerID: input.ExcludeOwnerID,
		Search:         toNullText(input.Search),
	})
	if err != nil {
		return nil, fmt.Errorf("discover shops: %w", err)
	}

	result := &DiscoverShopsResult{
		Shops: make([]ShopSummaryItem, len(rows)),
		Page:  input.Page,
		Limit: input.Limit,
	}
	for i, row := range rows {
		result.Total = row.TotalCount
		item := ShopSummaryItem{
			ID:              row.ID,
			Name:            row.Name,
			ProfileImageURL: row.ProfileImageUrl,
			CoverImageURL:   row.CoverImageUrl,
			AddressLine:     row.AddressLine,
			Latitude:        row.Latitude,
			Longitude:       row.Longitude,
			ServiceMode:     row.ServiceMode,
			AverageRating:   row.AverageRating,
			ReviewCount:     row.ReviewCount,
			PriceMin:        row.PriceMin,
			PriceMax:        row.PriceMax,
			CategoryNames:   row.CategoryNames,
			ServiceNames:    row.ServiceNames,
		}
		// -1 is the query's sentinel for "no lat/lng origin given" (see
		// DiscoverShops in shops.sql) — never expose it as a real distance.
		if row.DistanceKm >= 0 {
			distanceKm := row.DistanceKm
			item.DistanceKm = &distanceKm
		}
		result.Shops[i] = item
	}
	if input.Limit > 0 {
		result.TotalPages = int((result.Total + int64(input.Limit) - 1) / int64(input.Limit))
	}
	if result.TotalPages < 1 {
		result.TotalPages = 1
	}
	return result, nil
}

func toNullFloat8(f *float64) pgtype.Float8 {
	if f == nil {
		return pgtype.Float8{Valid: false}
	}
	return pgtype.Float8{Float64: *f, Valid: true}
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
