package auth

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/ChanreachTry/mending-backend/internal/db/sqlc"
)

type Repository interface {
	UpsertUser(ctx context.Context, arg sqlc.UpsertUserParams) (*User, error)
	GetUserByID(ctx context.Context, id uuid.UUID) (*User, error)
	GetUserByEmail(ctx context.Context, email string) (*User, error)
	UpdateUserProfile(ctx context.Context, arg sqlc.UpdateUserProfileParams) (*User, error)

	UpsertAuthAccount(ctx context.Context, arg sqlc.UpsertAuthAccountParams) (*AuthAccount, error)
	GetAuthAccountByProvider(ctx context.Context, arg sqlc.GetAuthAccountByProviderParams) (*AuthAccount, error)

	CreateSession(ctx context.Context, arg sqlc.CreateSessionParams) (*Session, error)
	GetSessionByTokenHash(ctx context.Context, tokenHash string) (*SessionWithUser, error)
	DeleteSession(ctx context.Context, tokenHash string) error
	DeleteAllUserSessions(ctx context.Context, userID uuid.UUID) error
	DeleteExpiredSessions(ctx context.Context) error

	GetRoleByName(ctx context.Context, name string) (*Role, error)
	AssignRoleToUser(ctx context.Context, userID, roleID uuid.UUID) error
	GetUserRoles(ctx context.Context, userID uuid.UUID) ([]Role, error)
}

type repository struct {
	queries *sqlc.Queries
}

func NewRepository(queries *sqlc.Queries) Repository {
	return &repository{queries: queries}
}

func (r *repository) UpsertUser(ctx context.Context, arg sqlc.UpsertUserParams) (*User, error) {
	user, err := r.queries.UpsertUser(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("upsert user: %w", err)
	}
	return userFromDB(user), nil
}

func (r *repository) GetUserByID(ctx context.Context, id uuid.UUID) (*User, error) {
	user, err := r.queries.GetUserByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get user by ID: %w", err)
	}
	return userFromDB(user), nil
}

func (r *repository) GetUserByEmail(ctx context.Context, email string) (*User, error) {
	user, err := r.queries.GetUserByEmail(ctx, email)
	if err != nil {
		return nil, fmt.Errorf("get user by email: %w", err)
	}
	return userFromDB(user), nil
}

func (r *repository) UpdateUserProfile(ctx context.Context, arg sqlc.UpdateUserProfileParams) (*User, error) {
	user, err := r.queries.UpdateUserProfile(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("update user profile: %w", err)
	}
	return userFromDB(user), nil
}

func (r *repository) UpsertAuthAccount(ctx context.Context, arg sqlc.UpsertAuthAccountParams) (*AuthAccount, error) {
	account, err := r.queries.UpsertAuthAccount(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("upsert auth account: %w", err)
	}
	return authAccountFromDB(account), nil
}

func (r *repository) GetAuthAccountByProvider(ctx context.Context, arg sqlc.GetAuthAccountByProviderParams) (*AuthAccount, error) {
	account, err := r.queries.GetAuthAccountByProvider(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("get auth account by provider: %w", err)
	}
	return authAccountFromDB(account), nil
}

func (r *repository) CreateSession(ctx context.Context, arg sqlc.CreateSessionParams) (*Session, error) {
	session, err := r.queries.CreateSession(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}
	return sessionFromDB(session), nil
}

func (r *repository) GetSessionByTokenHash(ctx context.Context, tokenHash string) (*SessionWithUser, error) {
	session, err := r.queries.GetSessionByTokenHash(ctx, tokenHash)
	if err != nil {
		return nil, fmt.Errorf("get session by token hash: %w", err)
	}
	return sessionWithUserFromDB(session), nil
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

func (r *repository) DeleteExpiredSessions(ctx context.Context) error {
	if err := r.queries.DeleteExpiredSessions(ctx); err != nil {
		return fmt.Errorf("delete expired sessions: %w", err)
	}
	return nil
}

func (r *repository) GetRoleByName(ctx context.Context, name string) (*Role, error) {
	role, err := r.queries.GetRoleByName(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("get role by name: %w", err)
	}
	return &Role{
		ID:          role.ID,
		Name:        role.Name,
		Description: role.Description,
	}, nil
}

func (r *repository) AssignRoleToUser(ctx context.Context, userID, roleID uuid.UUID) error {
	if _, err := r.queries.AssignRoleToUser(ctx, sqlc.AssignRoleToUserParams{
		UserID: userID,
		RoleID: roleID,
	}); err != nil {
		return fmt.Errorf("assign role to user: %w", err)
	}
	return nil
}

func (r *repository) GetUserRoles(ctx context.Context, userID uuid.UUID) ([]Role, error) {
	roles, err := r.queries.GetUserRoles(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("get user roles: %w", err)
	}
	result := make([]Role, len(roles))
	for i, role := range roles {
		result[i] = Role{
			ID:          role.ID,
			Name:        role.Name,
			Description: role.Description,
		}
	}
	return result, nil
}

func userFromDB(user sqlc.User) *User {
	return &User{
		ID:              user.ID,
		FirstName:       user.FirstName,
		LastName:        user.LastName,
		Username:        user.Username,
		Email:           user.Email,
		EmailVerified:   user.EmailVerified,
		PhoneNumber:     user.PhoneNumber,
		ProfileImageURL: user.ProfileImageUrl,
		ProfileComplete: user.ProfileComplete,
		CreatedAt:       user.CreatedAt,
		UpdatedAt:       user.UpdatedAt,
	}
}

func authAccountFromDB(account sqlc.AuthAccount) *AuthAccount {
	return &AuthAccount{
		ID:             account.ID,
		UserID:         account.UserID,
		Provider:       string(account.Provider),
		ProviderUserID: account.ProviderUserID,
		CreatedAt:      account.CreatedAt,
	}
}

func sessionFromDB(session sqlc.Session) *Session {
	return &Session{
		ID:        session.ID,
		UserID:    session.UserID,
		TokenHash: session.TokenHash,
		ExpiresAt: session.ExpiresAt,
		CreatedAt: session.CreatedAt,
	}
}

func sessionWithUserFromDB(session sqlc.GetSessionByTokenHashRow) *SessionWithUser {
	return &SessionWithUser{
		Session: &Session{
			ID:        session.ID,
			UserID:    session.UserID,
			TokenHash: session.TokenHash,
			ExpiresAt: session.ExpiresAt,
			CreatedAt: session.CreatedAt,
		},
		User: &User{
			ID:              session.UserID_2,
			FirstName:       session.FirstName,
			LastName:        session.LastName,
			Username:        session.Username,
			Email:           session.Email,
			ProfileImageURL: session.ProfileImageUrl,
			ProfileComplete: session.ProfileComplete,
		},
	}
}
