package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ChanreachTry/mending-backend/internal/db/sqlc"
)

type Repository interface {
	CreateUserWithAuthAccount(ctx context.Context, params CreateUserWithAccountParams) (*User, error)
	GetUserByID(ctx context.Context, id uuid.UUID) (*User, error)
	GetUserByEmail(ctx context.Context, email string) (*User, error)
	CompleteCustomerProfile(ctx context.Context, params CompleteCustomerProfileParams) (*User, error)
	GetAuthAccountByProvider(ctx context.Context, params GetAuthAccountByProviderParams) (*AuthAccount, error)
	GetLocalAccountByUsername(ctx context.Context, username string) (*AuthAccount, error)
	// GetPasswordChangedAt reports when the user's local (username/password)
	// credentials last changed, so previously issued access tokens can be
	// rejected immediately on password change instead of waiting out their
	// TTL. hasLocalPassword is false for OAuth-only accounts (customer/shop
	// owner), which have no auth_accounts row to invalidate against.
	GetPasswordChangedAt(ctx context.Context, userID uuid.UUID) (changedAt time.Time, hasLocalPassword bool, err error)

	CreateSession(ctx context.Context, params CreateSessionParams) (*Session, error)
	GetSessionByTokenHash(ctx context.Context, tokenHash string) (*SessionWithUser, error)
	DeleteSession(ctx context.Context, tokenHash string) error
	DeleteAllUserSessions(ctx context.Context, userID uuid.UUID) error

	GetRoleByName(ctx context.Context, name string) (*Role, error)
	AssignRoleToUser(ctx context.Context, userID, roleID uuid.UUID) error
	GetUserRoles(ctx context.Context, userID uuid.UUID) ([]Role, error)

	IsTechnicianActive(ctx context.Context, userID uuid.UUID) (bool, error)
	HasShop(ctx context.Context, userID uuid.UUID) (bool, error)
}

type repository struct {
	pool    *pgxpool.Pool
	queries *sqlc.Queries
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return &repository{pool: pool, queries: sqlc.New(pool)}
}

func (r *repository) CreateUserWithAuthAccount(ctx context.Context, p CreateUserWithAccountParams) (*User, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	q := sqlc.New(tx)

	user, err := q.CreateUser(ctx, sqlc.CreateUserParams{
		FullName:          p.FullName,
		Username:          p.Username,
		Email:             toNullText(p.Email),
		PhoneNumber:       toNullText(p.PhoneNumber),
		ProfileImageUrl:   toNullText(p.ProfileImageURL),
		IsEmailVerified:   p.IsEmailVerified,
		IsProfileComplete: p.IsProfileComplete,
	})
	if err != nil {
		return nil, fmt.Errorf("create user: %w", err)
	}

	if err := q.CreateAuthAccount(ctx, sqlc.CreateAuthAccountParams{
		UserID:         user.ID,
		Provider:       sqlc.AuthProvider(p.Provider),
		ProviderUserID: p.ProviderUserID,
	}); err != nil {
		return nil, fmt.Errorf("create auth account: %w", err)
	}

	role, err := q.GetRoleByName(ctx, p.RoleName)
	if err != nil {
		return nil, fmt.Errorf("get role %q: %w", p.RoleName, err)
	}

	if err := q.AssignRoleToUser(ctx, sqlc.AssignRoleToUserParams{
		UserID: user.ID,
		RoleID: role.ID,
	}); err != nil {
		return nil, fmt.Errorf("assign role: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}

	return userFromDB(user), nil
}

func (r *repository) GetUserByID(ctx context.Context, id uuid.UUID) (*User, error) {
	user, err := r.queries.GetUserByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get user by id: %w", err)
	}
	return userFromDB(user), nil
}

func (r *repository) GetUserByEmail(ctx context.Context, email string) (*User, error) {
	user, err := r.queries.GetUserByEmail(ctx, pgtype.Text{String: email, Valid: true})
	if err != nil {
		return nil, fmt.Errorf("get user by email: %w", err)
	}
	return userFromDB(user), nil
}

func (r *repository) CompleteCustomerProfile(ctx context.Context, p CompleteCustomerProfileParams) (*User, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	q := sqlc.New(tx)

	user, err := q.CompleteUserProfile(ctx, sqlc.CompleteUserProfileParams{
		ID:              p.UserID,
		FullName:        p.FullName,
		PhoneNumber:     toNullText(p.PhoneNumber),
		ProfileImageUrl: toNullText(p.ProfileImageURL),
	})
	if err != nil {
		return nil, fmt.Errorf("complete user profile: %w", err)
	}

	if _, err := q.CreateCustomerAddress(ctx, sqlc.CreateCustomerAddressParams{
		UserID:      p.UserID,
		Label:       p.Address.Label,
		AddressLine: p.Address.AddressLine,
		Longitude:   p.Address.Longitude,
		Latitude:    p.Address.Latitude,
		IsDefault:   true,
	}); err != nil {
		return nil, fmt.Errorf("create customer address: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}

	return userFromDB(user), nil
}

func (r *repository) GetLocalAccountByUsername(ctx context.Context, username string) (*AuthAccount, error) {
	row, err := r.queries.GetLocalAccountByUsername(ctx, username)
	if err != nil {
		return nil, fmt.Errorf("get local account by username: %w", err)
	}
	return authAccountFromDB(row), nil
}

func (r *repository) GetPasswordChangedAt(ctx context.Context, userID uuid.UUID) (time.Time, bool, error) {
	row, err := r.queries.GetLocalAccountByUserID(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return time.Time{}, false, nil
		}
		return time.Time{}, false, fmt.Errorf("get password changed at: %w", err)
	}
	return row.PasswordChangedAt, true, nil
}

func (r *repository) GetAuthAccountByProvider(ctx context.Context, p GetAuthAccountByProviderParams) (*AuthAccount, error) {
	row, err := r.queries.GetAuthAccountByProvider(ctx, sqlc.GetAuthAccountByProviderParams{
		Provider:       sqlc.AuthProvider(p.Provider),
		ProviderUserID: p.ProviderUserID,
	})
	if err != nil {
		return nil, fmt.Errorf("get auth account by provider: %w", err)
	}
	return &AuthAccount{
		ID:             row.ID,
		UserID:         row.UserID,
		Provider:       string(row.Provider),
		ProviderUserID: row.ProviderUserID,
		CreatedAt:      row.CreatedAt,
		UpdatedAt:      row.UpdatedAt,
	}, nil
}

func (r *repository) CreateSession(ctx context.Context, p CreateSessionParams) (*Session, error) {
	session, err := r.queries.CreateSession(ctx, sqlc.CreateSessionParams{
		UserID:    p.UserID,
		TokenHash: p.TokenHash,
		ExpiresAt: p.ExpiresAt,
	})
	if err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}
	return sessionFromDB(session), nil
}

func (r *repository) GetSessionByTokenHash(ctx context.Context, tokenHash string) (*SessionWithUser, error) {
	row, err := r.queries.GetSessionByTokenHash(ctx, tokenHash)
	if err != nil {
		return nil, fmt.Errorf("get session by token hash: %w", err)
	}
	return &SessionWithUser{
		Session: sessionFromDB(row.Session),
		User:    userFromDB(row.User),
	}, nil
}

func (r *repository) DeleteSession(ctx context.Context, tokenHash string) error {
	if err := r.queries.DeleteSession(ctx, tokenHash); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

func (r *repository) DeleteAllUserSessions(ctx context.Context, userID uuid.UUID) error {
	if err := r.queries.DeleteAllUserSessions(ctx, userID); err != nil {
		return fmt.Errorf("delete all user sessions: %w", err)
	}
	return nil
}

func (r *repository) GetRoleByName(ctx context.Context, name string) (*Role, error) {
	role, err := r.queries.GetRoleByName(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("get role by name: %w", err)
	}
	return &Role{ID: role.ID, Name: role.Name}, nil
}

func (r *repository) AssignRoleToUser(ctx context.Context, userID, roleID uuid.UUID) error {
	if err := r.queries.AssignRoleToUser(ctx, sqlc.AssignRoleToUserParams{
		UserID: userID,
		RoleID: roleID,
	}); err != nil {
		return fmt.Errorf("assign role to user: %w", err)
	}
	return nil
}

func (r *repository) GetUserRoles(ctx context.Context, userID uuid.UUID) ([]Role, error) {
	rows, err := r.queries.GetUserRoles(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("get user roles: %w", err)
	}
	roles := make([]Role, len(rows))
	for i, row := range rows {
		roles[i] = Role{ID: row.ID, Name: row.Name}
	}
	return roles, nil
}

func (r *repository) IsTechnicianActive(ctx context.Context, userID uuid.UUID) (bool, error) {
	active, err := r.queries.IsTechnicianActiveByUserID(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("check technician active: %w", err)
	}
	return active, nil
}

func (r *repository) HasShop(ctx context.Context, userID uuid.UUID) (bool, error) {
	exists, err := r.queries.HasShopByOwnerID(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("check has shop: %w", err)
	}
	return exists, nil
}

func authAccountFromDB(a sqlc.AuthAccount) *AuthAccount {
	return &AuthAccount{
		ID:             a.ID,
		UserID:         a.UserID,
		Provider:       string(a.Provider),
		ProviderUserID: a.ProviderUserID,
		PasswordHash:   a.PasswordHash.String,
		CreatedAt:      a.CreatedAt,
		UpdatedAt:      a.UpdatedAt,
	}
}

func userFromDB(u sqlc.User) *User {
	return &User{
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

func sessionFromDB(s sqlc.Session) *Session {
	return &Session{
		ID:        s.ID,
		UserID:    s.UserID,
		TokenHash: s.TokenHash,
		ExpiresAt: s.ExpiresAt,
		CreatedAt: s.CreatedAt,
	}
}

func toNullText(s string) pgtype.Text {
	if s == "" {
		return pgtype.Text{Valid: false}
	}
	return pgtype.Text{String: s, Valid: true}
}
