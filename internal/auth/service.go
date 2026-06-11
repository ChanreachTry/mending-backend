package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/crypto/bcrypt"

	"github.com/ChanreachTry/mending-backend/internal/auth/provider"
	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/db/sqlc"
)

type Service interface {
	BuildGoogleAuthURL(state string) (string, error)
	AuthenticateWithGoogle(ctx context.Context, code, role string) (*CallbackResult, error)
	LoginWithPassword(ctx context.Context, username, password string) (*CallbackResult, error)
	IsProfileComplete(ctx context.Context, userID uuid.UUID) (bool, error)
	CompleteProfile(ctx context.Context, input CompleteProfileInput) (*CompleteProfileResult, error)
	IssueTokensForUser(ctx context.Context, userID uuid.UUID) (*CallbackResult, error)
	RefreshAccessToken(ctx context.Context, rawRefreshToken string) (*TokenRefreshResult, error)
	Logout(ctx context.Context, rawRefreshToken string) error
	LogoutAll(ctx context.Context, userID uuid.UUID) error
}

type service struct {
	repo     Repository
	registry *provider.Registry
	cfg      *config.AuthConfig
}

func NewService(repo Repository, registry *provider.Registry, cfg *config.AuthConfig) Service {
	return &service{repo: repo, registry: registry, cfg: cfg}
}

func (s *service) BuildGoogleAuthURL(state string) (string, error) {
	p, err := s.registry.Get("google")
	if err != nil {
		return "", fmt.Errorf("get google provider: %w", err)
	}
	return p.AuthURL(state), nil
}

func (s *service) AuthenticateWithGoogle(ctx context.Context, code, role string) (*CallbackResult, error) {
	if role != "customer" && role != "shop_owner" {
		return nil, ErrInvalidRole
	}

	p, err := s.registry.Get("google")
	if err != nil {
		return nil, fmt.Errorf("get google provider: %w", err)
	}

	info, err := p.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("exchange google code: %w", err)
	}

	existing, err := s.repo.GetAuthAccountByProvider(ctx, sqlc.GetAuthAccountByProviderParams{
		Provider:       sqlc.AuthProviderGoogle,
		ProviderUserID: info.ProviderUserID,
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("check auth account: %w", err)
	}

	if existing != nil {
		user, err := s.repo.GetUserByID(ctx, existing.UserID)
		if err != nil {
			return nil, fmt.Errorf("get user: %w", err)
		}

		if err := s.ensureRole(ctx, user.ID, role); err != nil {
			return nil, fmt.Errorf("ensure role: %w", err)
		}

		roles, err := s.repo.GetUserRoles(ctx, user.ID)
		if err != nil {
			return nil, fmt.Errorf("get user roles: %w", err)
		}

		return s.issueTokens(ctx, user, roles)
	}

	_, err = s.repo.GetUserByEmail(ctx, info.Email)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("check email: %w", err)
	}
	if err == nil {
		return nil, ErrEmailConflict
	}

	fullName := strings.TrimSpace(info.FirstName + " " + info.LastName)
	if fullName == "" {
		fullName = info.Email
	}

	user, err := s.createUserWithRetry(ctx, sqlc.CreateUserParams{
		FullName:        fullName,
		Username:        deriveUsername(info.Email),
		Email:           pgtype.Text{String: info.Email, Valid: true},
		PhoneNumber:     pgtype.Text{Valid: false},
		ProfileImageUrl: toNullText(info.Picture),
		IsEmailVerified: info.EmailVerified,
	}, 3)
	if err != nil {
		return nil, err
	}

	if err := s.repo.CreateAuthAccount(ctx, sqlc.CreateAuthAccountParams{
		UserID:         user.ID,
		Provider:       sqlc.AuthProviderGoogle,
		ProviderUserID: info.ProviderUserID,
		PasswordHash:   pgtype.Text{Valid: false},
	}); err != nil {
		return nil, fmt.Errorf("create auth account: %w", err)
	}

	if err := s.ensureRole(ctx, user.ID, role); err != nil {
		return nil, fmt.Errorf("ensure role: %w", err)
	}

	roles, err := s.repo.GetUserRoles(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("get user roles: %w", err)
	}

	return s.issueTokens(ctx, user, roles)
}

func (s *service) LoginWithPassword(ctx context.Context, username, password string) (*CallbackResult, error) {
	account, err := s.repo.GetLocalAccountByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInvalidCredentials
		}
		return nil, fmt.Errorf("get local account: %w", err)
	}

	if err := bcrypt.CompareHashAndPassword([]byte(account.PasswordHash), []byte(password)); err != nil {
		return nil, ErrInvalidCredentials
	}

	user, err := s.repo.GetUserByID(ctx, account.UserID)
	if err != nil {
		return nil, fmt.Errorf("get user: %w", err)
	}

	roles, err := s.repo.GetUserRoles(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("get user roles: %w", err)
	}

	return s.issueTokens(ctx, user, roles)
}

func (s *service) IsProfileComplete(ctx context.Context, userID uuid.UUID) (bool, error) {
	user, err := s.repo.GetUserByID(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("get user: %w", err)
	}
	return user.IsProfileComplete, nil
}

func (s *service) CompleteProfile(ctx context.Context, input CompleteProfileInput) (*CompleteProfileResult, error) {
	current, err := s.repo.GetUserByID(ctx, input.UserID)
	if err != nil {
		return nil, fmt.Errorf("get user: %w", err)
	}

	if current.IsProfileComplete {
		return nil, ErrProfileAlreadyComplete
	}

	fullName := strings.TrimSpace(input.FullName)
	if fullName == "" {
		fullName = current.FullName
	}

	profileImageURL := input.ProfileImageURL
	if profileImageURL == "" {
		profileImageURL = current.ProfileImageURL
	}

	user, err := s.repo.CompleteCustomerProfile(ctx,
		sqlc.CompleteUserProfileParams{
			ID:              input.UserID,
			FullName:        fullName,
			PhoneNumber:     toNullText(input.PhoneNumber),
			ProfileImageUrl: toNullText(profileImageURL),
		},
		sqlc.CreateCustomerAddressParams{
			UserID:      input.UserID,
			Label:       input.Address.Label,
			AddressLine: input.Address.AddressLine,
			Longitude:   input.Address.Longitude,
			Latitude:    input.Address.Latitude,
			IsDefault:   true,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("complete profile: %w", err)
	}

	roles, err := s.repo.GetUserRoles(ctx, input.UserID)
	if err != nil {
		return nil, fmt.Errorf("get user roles: %w", err)
	}

	accessToken, err := GenerateAccessToken(
		s.cfg.JWTSecret,
		s.cfg.AccessTokenTTL,
		user.ID,
		user.Email,
		roleNames(roles),
		user.IsProfileComplete,
	)
	if err != nil {
		return nil, fmt.Errorf("generate access token: %w", err)
	}

	return &CompleteProfileResult{AccessToken: accessToken, User: user}, nil
}

func (s *service) RefreshAccessToken(ctx context.Context, rawRefreshToken string) (*TokenRefreshResult, error) {
	hash := HashToken(rawRefreshToken)

	result, err := s.repo.GetSessionByTokenHash(ctx, hash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrSessionNotFound
		}
		return nil, fmt.Errorf("get session: %w", err)
	}

	if result.Session.IsExpired() {
		return nil, ErrSessionExpired
	}

	roles, err := s.repo.GetUserRoles(ctx, result.User.ID)
	if err != nil {
		return nil, fmt.Errorf("get user roles: %w", err)
	}

	accessToken, err := GenerateAccessToken(
		s.cfg.JWTSecret,
		s.cfg.AccessTokenTTL,
		result.User.ID,
		result.User.Email,
		roleNames(roles),
		result.User.IsProfileComplete,
	)
	if err != nil {
		return nil, fmt.Errorf("generate access token: %w", err)
	}

	out := &TokenRefreshResult{AccessToken: accessToken}

	if time.Until(result.Session.ExpiresAt) < s.cfg.RefreshTokenRenewBefore {
		newRaw, newHash, err := newRefreshToken()
		if err != nil {
			return nil, err
		}

		if err := s.repo.DeleteSession(ctx, hash); err != nil {
			return nil, fmt.Errorf("delete old session: %w", err)
		}

		if _, err = s.repo.CreateSession(ctx, sqlc.CreateSessionParams{
			UserID:    result.User.ID,
			TokenHash: newHash,
			ExpiresAt: time.Now().Add(s.cfg.RefreshTokenTTL),
		}); err != nil {
			return nil, fmt.Errorf("create rotated session: %w", err)
		}

		out.RefreshToken = newRaw
	}

	return out, nil
}

func (s *service) Logout(ctx context.Context, rawRefreshToken string) error {
	hash := HashToken(rawRefreshToken)
	if err := s.repo.DeleteSession(ctx, hash); err != nil {
		return fmt.Errorf("logout: %w", err)
	}
	return nil
}

func (s *service) LogoutAll(ctx context.Context, userID uuid.UUID) error {
	if err := s.repo.DeleteAllUserSessions(ctx, userID); err != nil {
		return fmt.Errorf("logout all: %w", err)
	}
	return nil
}

func (s *service) IssueTokensForUser(ctx context.Context, userID uuid.UUID) (*CallbackResult, error) {
	user, err := s.repo.GetUserByID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("get user: %w", err)
	}
	roles, err := s.repo.GetUserRoles(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("get user roles: %w", err)
	}
	return s.issueTokens(ctx, user, roles)
}

func (s *service) issueTokens(ctx context.Context, user *User, roles []Role) (*CallbackResult, error) {
	accessToken, err := GenerateAccessToken(
		s.cfg.JWTSecret,
		s.cfg.AccessTokenTTL,
		user.ID,
		user.Email,
		roleNames(roles),
		user.IsProfileComplete,
	)
	if err != nil {
		return nil, fmt.Errorf("generate access token: %w", err)
	}

	rawRefresh, hashRefresh, err := newRefreshToken()
	if err != nil {
		return nil, err
	}

	if _, err = s.repo.CreateSession(ctx, sqlc.CreateSessionParams{
		UserID:    user.ID,
		TokenHash: hashRefresh,
		ExpiresAt: time.Now().Add(s.cfg.RefreshTokenTTL),
	}); err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}

	return &CallbackResult{
		AccessToken:  accessToken,
		RefreshToken: rawRefresh,
		Roles:        roleNames(roles),
		User:         user,
	}, nil
}

func (s *service) ensureRole(ctx context.Context, userID uuid.UUID, roleName string) error {
	role, err := s.repo.GetRoleByName(ctx, roleName)
	if err != nil {
		return fmt.Errorf("get role %q: %w", roleName, err)
	}
	if err := s.repo.AssignRoleToUser(ctx, userID, role.ID); err != nil {
		return fmt.Errorf("assign role: %w", err)
	}
	return nil
}

func (s *service) createUserWithRetry(ctx context.Context, params sqlc.CreateUserParams, maxAttempts int) (*User, error) {
	base := params.Username
	for attempt := range maxAttempts {
		if attempt > 0 {
			params.Username = fmt.Sprintf("%s_%s", base, randomSuffix(4))
		}
		user, err := s.repo.CreateUser(ctx, params)
		if err == nil {
			return user, nil
		}
		if isUniqueViolation(err, "users_username_key") && attempt < maxAttempts-1 {
			continue
		}
		if isUniqueViolation(err, "users_username_key") {
			return nil, ErrUsernameTaken
		}
		return nil, fmt.Errorf("create user: %w", err)
	}
	return nil, ErrUsernameTaken
}

func randomSuffix(n int) string {
	const chars = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = chars[b[i]%byte(len(chars))]
	}
	return string(b)
}

var nonAlphanumeric = regexp.MustCompile(`[^a-z0-9]`)

func deriveUsername(email string) string {
	local := strings.SplitN(email, "@", 2)[0]
	clean := nonAlphanumeric.ReplaceAllString(strings.ToLower(local), "_")
	clean = strings.Trim(clean, "_")
	if len(clean) > 40 {
		clean = clean[:40]
	}
	if clean == "" {
		clean = "user"
	}
	return clean
}

func newRefreshToken() (raw, hash string, err error) {
	raw, err = GenerateRefreshToken()
	if err != nil {
		return "", "", fmt.Errorf("generate refresh token: %w", err)
	}
	return raw, HashToken(raw), nil
}

func roleNames(roles []Role) []string {
	names := make([]string, len(roles))
	for i, r := range roles {
		names[i] = r.Name
	}
	return names
}

func isUniqueViolation(err error, constraint string) bool {
	type pgErr interface {
		SQLState() string
		ConstraintName() string
	}
	var pe pgErr
	if errors.As(err, &pe) {
		if pe.SQLState() != "23505" {
			return false
		}
		return constraint == "" || pe.ConstraintName() == constraint
	}
	if constraint != "" {
		return strings.Contains(err.Error(), constraint)
	}
	return false
}
