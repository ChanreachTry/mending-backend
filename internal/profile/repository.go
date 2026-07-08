package profile

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ChanreachTry/mending-backend/internal/db/sqlc"
)

type Repository interface {
	GetUserByID(ctx context.Context, id uuid.UUID) (*Profile, error)
	GetUserByEmail(ctx context.Context, email string) (*Profile, error)
	UpdateProfile(ctx context.Context, arg sqlc.UpdateUserProfileParams) (*Profile, error)
	UpdateEmail(ctx context.Context, userID uuid.UUID, email string) (*Profile, error)
	MarkEmailVerified(ctx context.Context, userID uuid.UUID) error

	GetLocalAccount(ctx context.Context, userID uuid.UUID) (*LocalAccount, error)
	UpdatePassword(ctx context.Context, userID uuid.UUID, hash string) error

	CreateAddress(ctx context.Context, arg sqlc.CreateCustomerAddressParams) (*Address, error)
	ListAddresses(ctx context.Context, userID uuid.UUID) ([]*Address, error)
	GetAddress(ctx context.Context, id, userID uuid.UUID) (*Address, error)
	UpdateAddress(ctx context.Context, arg sqlc.UpdateCustomerAddressParams) (*Address, error)
	SetDefaultAddress(ctx context.Context, id, userID uuid.UUID) error
	UnsetDefaultAddress(ctx context.Context, id, userID uuid.UUID) error
	DeleteAddress(ctx context.Context, id, userID uuid.UUID) error
}

type LocalAccount struct {
	UserID       uuid.UUID
	PasswordHash string
}

type repository struct {
	queries *sqlc.Queries
}

func NewRepository(queries *sqlc.Queries) Repository {
	return &repository{queries: queries}
}

func (r *repository) GetUserByID(ctx context.Context, id uuid.UUID) (*Profile, error) {
	u, err := r.queries.GetUserByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get user by id: %w", err)
	}
	return profileFromDB(u), nil
}

func (r *repository) GetUserByEmail(ctx context.Context, email string) (*Profile, error) {
	u, err := r.queries.GetUserByEmail(ctx, pgtype.Text{String: email, Valid: true})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get user by email: %w", err)
	}
	return profileFromDB(u), nil
}

func (r *repository) UpdateProfile(ctx context.Context, arg sqlc.UpdateUserProfileParams) (*Profile, error) {
	u, err := r.queries.UpdateUserProfile(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("update user profile: %w", err)
	}
	return profileFromDB(u), nil
}

// UpdateEmail sets the account's email, or clears it back to SQL NULL when
// email is "" (not an empty-string value) — the users.email column has a
// UNIQUE constraint, and Postgres only allows that for NULL, not for
// repeated empty strings, which would break the second technician to
// remove their email.
func (r *repository) UpdateEmail(ctx context.Context, userID uuid.UUID, email string) (*Profile, error) {
	var emailParam pgtype.Text
	if email == "" {
		emailParam = pgtype.Text{Valid: false}
	} else {
		emailParam = pgtype.Text{String: email, Valid: true}
	}
	u, err := r.queries.UpdateUserEmail(ctx, sqlc.UpdateUserEmailParams{
		ID:    userID,
		Email: emailParam,
	})
	if err != nil {
		return nil, fmt.Errorf("update user email: %w", err)
	}
	return profileFromDB(u), nil
}

func (r *repository) MarkEmailVerified(ctx context.Context, userID uuid.UUID) error {
	if err := r.queries.MarkEmailVerified(ctx, userID); err != nil {
		return fmt.Errorf("mark email verified: %w", err)
	}
	return nil
}

func (r *repository) GetLocalAccount(ctx context.Context, userID uuid.UUID) (*LocalAccount, error) {
	row, err := r.queries.GetLocalAccountByUserID(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get local account: %w", err)
	}
	return &LocalAccount{
		UserID:       row.UserID,
		PasswordHash: row.PasswordHash.String,
	}, nil
}

func (r *repository) UpdatePassword(ctx context.Context, userID uuid.UUID, hash string) error {
	if err := r.queries.UpdatePasswordHash(ctx, sqlc.UpdatePasswordHashParams{
		UserID:       userID,
		PasswordHash: pgtype.Text{String: hash, Valid: true},
	}); err != nil {
		return fmt.Errorf("update password hash: %w", err)
	}
	return nil
}

func (r *repository) CreateAddress(ctx context.Context, arg sqlc.CreateCustomerAddressParams) (*Address, error) {
	row, err := r.queries.CreateCustomerAddress(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("create customer address: %w", err)
	}
	return &Address{
		ID:          row.ID,
		UserID:      row.UserID,
		Label:       row.Label,
		AddressLine: row.AddressLine,
		Longitude:   toFloat64(row.Longitude),
		Latitude:    toFloat64(row.Latitude),
		IsDefault:   row.IsDefault,
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
	}, nil
}

func (r *repository) ListAddresses(ctx context.Context, userID uuid.UUID) ([]*Address, error) {
	rows, err := r.queries.GetCustomerAddresses(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list customer addresses: %w", err)
	}
	addrs := make([]*Address, len(rows))
	for i, row := range rows {
		addrs[i] = &Address{
			ID:          row.ID,
			UserID:      row.UserID,
			Label:       row.Label,
			AddressLine: row.AddressLine,
			Longitude:   toFloat64(row.Longitude),
			Latitude:    toFloat64(row.Latitude),
			IsDefault:   row.IsDefault,
			CreatedAt:   row.CreatedAt,
			UpdatedAt:   row.UpdatedAt,
		}
	}
	return addrs, nil
}

func (r *repository) GetAddress(ctx context.Context, id, userID uuid.UUID) (*Address, error) {
	row, err := r.queries.GetCustomerAddressByID(ctx, sqlc.GetCustomerAddressByIDParams{
		ID:     id,
		UserID: userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrAddressNotFound
		}
		return nil, fmt.Errorf("get customer address: %w", err)
	}
	return &Address{
		ID:          row.ID,
		UserID:      row.UserID,
		Label:       row.Label,
		AddressLine: row.AddressLine,
		Longitude:   toFloat64(row.Longitude),
		Latitude:    toFloat64(row.Latitude),
		IsDefault:   row.IsDefault,
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
	}, nil
}

func (r *repository) UpdateAddress(ctx context.Context, arg sqlc.UpdateCustomerAddressParams) (*Address, error) {
	row, err := r.queries.UpdateCustomerAddress(ctx, arg)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrAddressNotFound
		}
		return nil, fmt.Errorf("update customer address: %w", err)
	}
	return &Address{
		ID:          row.ID,
		UserID:      row.UserID,
		Label:       row.Label,
		AddressLine: row.AddressLine,
		Longitude:   toFloat64(row.Longitude),
		Latitude:    toFloat64(row.Latitude),
		IsDefault:   row.IsDefault,
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
	}, nil
}

func (r *repository) SetDefaultAddress(ctx context.Context, id, userID uuid.UUID) error {
	if err := r.queries.SetDefaultCustomerAddress(ctx, sqlc.SetDefaultCustomerAddressParams{
		ID:     id,
		UserID: userID,
	}); err != nil {
		return fmt.Errorf("set default address: %w", err)
	}
	return nil
}

func (r *repository) UnsetDefaultAddress(ctx context.Context, id, userID uuid.UUID) error {
	if err := r.queries.UnsetDefaultCustomerAddress(ctx, sqlc.UnsetDefaultCustomerAddressParams{
		ID:     id,
		UserID: userID,
	}); err != nil {
		return fmt.Errorf("unset default address: %w", err)
	}
	return nil
}

func (r *repository) DeleteAddress(ctx context.Context, id, userID uuid.UUID) error {
	if err := r.queries.DeleteCustomerAddress(ctx, sqlc.DeleteCustomerAddressParams{
		ID:     id,
		UserID: userID,
	}); err != nil {
		return fmt.Errorf("delete customer address: %w", err)
	}
	return nil
}

func profileFromDB(u sqlc.User) *Profile {
	return &Profile{
		ID:                u.ID,
		FullName:          u.FullName,
		Username:          u.Username,
		Email:             u.Email.String,
		PhoneNumber:       u.PhoneNumber.String,
		ProfileImageURL:   u.ProfileImageUrl.String,
		IsEmailVerified:   u.IsEmailVerified,
		IsProfileComplete: u.IsProfileComplete,
		CreatedAt:         u.CreatedAt,
		UpdatedAt:         u.UpdatedAt,
	}
}

func toFloat64(v interface{}) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case float32:
		return float64(n)
	case int64:
		return float64(n)
	case int32:
		return float64(n)
	}
	return 0
}
