package auth

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ChanreachTry/mending-backend/internal/db/sqlc"
)

type Repository interface {
	CreateUser(ctx context.Context, arg sqlc.CreateUserParams) (*User, error)
	GetUserByID(ctx context.Context, id uuid.UUID) (*User, error)
	GetUserByEmail(ctx context.Context, email string) (*User, error)
	CompleteCustomerProfile(ctx context.Context, profile sqlc.CompleteUserProfileParams, address sqlc.CreateCustomerAddressParams) (*User, error)

	CreateAuthAccount(ctx context.Context, arg sqlc.CreateAuthAccountParams) error
	GetAuthAccountByProvider(ctx context.Context, arg sqlc.GetAuthAccountByProviderParams) (*AuthAccount, error)
	GetLocalAccountByUsername(ctx context.Context, username string) (*AuthAccount, error)

	CreateSession(ctx context.Context, arg sqlc.CreateSessionParams) (*Session, error)
	GetSessionByTokenHash(ctx context.Context, tokenHash string) (*SessionWithUser, error)
	DeleteSession(ctx context.Context, tokenHash string) error
	DeleteAllUserSessions(ctx context.Context, userID uuid.UUID) error

	GetRoleByName(ctx context.Context, name string) (*Role, error)
	AssignRoleToUser(ctx context.Context, userID, roleID uuid.UUID) error
	GetUserRoles(ctx context.Context, userID uuid.UUID) ([]Role, error)
}

type repository struct {
	pool    *pgxpool.Pool
	queries *sqlc.Queries
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return &repository{pool: pool, queries: sqlc.New(pool)}
}

func (r *repository) CreateUser(ctx context.Context, arg sqlc.CreateUserParams) (*User, error) {
	user, err := r.queries.CreateUser(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("create user: %w", err)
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

func (r *repository) CompleteCustomerProfile(ctx context.Context, profile sqlc.CompleteUserProfileParams, address sqlc.CreateCustomerAddressParams) (*User, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	q := sqlc.New(tx)

	user, err := q.CompleteUserProfile(ctx, profile)
	if err != nil {
		return nil, fmt.Errorf("complete user profile: %w", err)
	}

	if _, err := q.CreateCustomerAddress(ctx, address); err != nil {
		return nil, fmt.Errorf("create customer address: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}

	return userFromDB(user), nil
}

func (r *repository) CreateAuthAccount(ctx context.Context, arg sqlc.CreateAuthAccountParams) error {
	if err := r.queries.CreateAuthAccount(ctx, arg); err != nil {
		return fmt.Errorf("create auth account: %w", err)
	}
	return nil
}

func (r *repository) GetLocalAccountByUsername(ctx context.Context, username string) (*AuthAccount, error) {
	row, err := r.queries.GetLocalAccountByUsername(ctx, username)
	if err != nil {
		return nil, fmt.Errorf("get local account by username: %w", err)
	}
	return authAccountFromDB(row), nil
}

func (r *repository) GetAuthAccountByProvider(ctx context.Context, arg sqlc.GetAuthAccountByProviderParams) (*AuthAccount, error) {
	row, err := r.queries.GetAuthAccountByProvider(ctx, arg)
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

func (r *repository) CreateSession(ctx context.Context, arg sqlc.CreateSessionParams) (*Session, error) {
	session, err := r.queries.CreateSession(ctx, arg)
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
