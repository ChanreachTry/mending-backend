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
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"

	"github.com/ChanreachTry/mending-backend/internal/auth/provider"
	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/storage"
	"github.com/ChanreachTry/mending-backend/internal/validation"
)

type Service interface {
	GoogleAuthURL(state string) (string, error)
	LoginWithGoogle(ctx context.Context, code, role string) (*CallbackResult, error)
	LoginWithPassword(ctx context.Context, username, password, role string) (*CallbackResult, error)

	GetUser(ctx context.Context, userID uuid.UUID) (*User, error)
	CompleteProfile(ctx context.Context, input CompleteProfileInput) (*CompleteProfileResult, error)

	IssueTokensForUser(ctx context.Context, userID uuid.UUID, role string) (*CallbackResult, error)
	RefreshAccessToken(ctx context.Context, rawRefreshToken string) (*TokenRefreshResult, error)

	Logout(ctx context.Context, rawRefreshToken string) error
	LogoutAll(ctx context.Context, userID uuid.UUID) error
}

type service struct {
	repo     Repository
	registry *provider.Registry
	cfg      *config.AuthConfig
	store    storage.Storage
	logger   *zap.Logger
}

func NewService(repo Repository, registry *provider.Registry, cfg *config.AuthConfig, store storage.Storage, logger *zap.Logger) Service {
	return &service{repo: repo, registry: registry, cfg: cfg, store: store, logger: logger}
}

// deleteStoredImage best-effort deletes a previously stored image after it
// has been successfully replaced. Failures are logged, not returned, since
// the replacement itself already succeeded.
func (s *service) deleteStoredImage(ctx context.Context, url string) {
	if url == "" {
		return
	}
	if err := s.store.DeleteByURL(ctx, url); err != nil {
		s.logger.Warn("failed to delete replaced image from storage", zap.String("url", url), zap.Error(err))
	}
}

func (s *service) GoogleAuthURL(state string) (string, error) {
	p, err := s.registry.Get("google")
	if err != nil {
		return "", fmt.Errorf("get google provider: %w", err)
	}
	return p.AuthURL(state), nil
}

func (s *service) LoginWithGoogle(ctx context.Context, code, role string) (*CallbackResult, error) {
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

	existing, err := s.repo.GetAuthAccountByProvider(ctx, GetAuthAccountByProviderParams{
		Provider:       "google",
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

		return s.issueTokens(ctx, user, role)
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

	user, err := s.createUserWithRetry(ctx, CreateUserWithAccountParams{
		FullName:        fullName,
		Username:        deriveUsername(info.Email),
		Email:           info.Email,
		ProfileImageURL: info.Picture,
		IsEmailVerified: info.EmailVerified,
		Provider:        "google",
		ProviderUserID:  info.ProviderUserID,
		RoleName:        role,
	}, 3)
	if err != nil {
		return nil, err
	}

	return s.issueTokens(ctx, user, role)
}

func (s *service) LoginWithPassword(ctx context.Context, username, password, role string) (*CallbackResult, error) {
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

	hasRole := false
	for _, r := range roles {
		if r.Name == role {
			hasRole = true
			break
		}
	}
	if !hasRole {
		return nil, ErrInvalidCredentials
	}

	if role == "technician" {
		active, err := s.repo.IsTechnicianActive(ctx, user.ID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, ErrInvalidCredentials
			}
			return nil, fmt.Errorf("check technician active: %w", err)
		}
		if !active {
			return nil, ErrInvalidCredentials
		}
	}

	return s.issueTokens(ctx, user, role)
}

func (s *service) GetUser(ctx context.Context, userID uuid.UUID) (*User, error) {
	user, err := s.repo.GetUserByID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("get user: %w", err)
	}
	return user, nil
}

func (s *service) CompleteProfile(ctx context.Context, input CompleteProfileInput) (*CompleteProfileResult, error) {
	current, err := s.repo.GetUserByID(ctx, input.UserID)
	if err != nil {
		return nil, fmt.Errorf("get user: %w", err)
	}

	if current.IsProfileComplete {
		return nil, ErrProfileAlreadyComplete
	}

	fullName, err := validation.ValidateFullName(input.FullName)
	if err != nil {
		return nil, err
	}
	normalizedPhone, err := validation.ValidatePhoneNumber(input.PhoneNumber)
	if err != nil {
		return nil, err
	}
	addressLabel, err := validation.ValidateAddressLabel(input.AddressLabel)
	if err != nil {
		return nil, err
	}
	addressLine, err := validation.ValidateAddressLine(input.AddressLine)
	if err != nil {
		return nil, err
	}
	lat, lng, err := validation.ValidateStringCoordinates(input.AddressLatitude, input.AddressLongitude)
	if err != nil {
		return nil, err
	}
	profileImageURL := input.ProfileImageURL
	var oldProfileImageURL string
	if profileImageURL == "" {
		profileImageURL = current.ProfileImageURL
	} else {
		oldProfileImageURL = current.ProfileImageURL
	}

	user, err := s.repo.CompleteCustomerProfile(ctx, CompleteCustomerProfileParams{
		UserID:          input.UserID,
		FullName:        fullName,
		PhoneNumber:     normalizedPhone,
		ProfileImageURL: profileImageURL,
		Address: AddressInput{
			Label:       addressLabel,
			AddressLine: addressLine,
			Latitude:    lat,
			Longitude:   lng,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("complete profile: %w", err)
	}
	s.deleteStoredImage(ctx, oldProfileImageURL)

	accessToken, err := GenerateAccessToken(
		s.cfg.JWTSecret,
		s.cfg.AccessTokenTTL,
		user.ID,
		user.Email,
		input.ActiveRole,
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

	refreshClaims, err := ParseRefreshToken(rawRefreshToken, s.cfg.JWTSecret)
	if err != nil {
		return nil, fmt.Errorf("parse refresh token: %w", err)
	}

	accessToken, err := GenerateAccessToken(
		s.cfg.JWTSecret,
		s.cfg.AccessTokenTTL,
		result.User.ID,
		result.User.Email,
		refreshClaims.Role,
		result.User.IsProfileComplete,
	)
	if err != nil {
		return nil, fmt.Errorf("generate access token: %w", err)
	}

	out := &TokenRefreshResult{AccessToken: accessToken}

	if time.Until(result.Session.ExpiresAt) < s.cfg.RefreshTokenRenewBefore {
		newRaw, newHash, err := newRefreshToken(s.cfg.JWTSecret, s.cfg.RefreshTokenTTL, result.User.ID, result.User.Email, refreshClaims.Role)
		if err != nil {
			return nil, err
		}

		if err := s.repo.DeleteSession(ctx, hash); err != nil {
			return nil, fmt.Errorf("delete old session: %w", err)
		}

		if _, err = s.repo.CreateSession(ctx, CreateSessionParams{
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

func (s *service) IssueTokensForUser(ctx context.Context, userID uuid.UUID, role string) (*CallbackResult, error) {
	user, err := s.repo.GetUserByID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("get user: %w", err)
	}
	return s.issueTokens(ctx, user, role)
}

func (s *service) issueTokens(ctx context.Context, user *User, role string) (*CallbackResult, error) {
	var hasShop bool
	if role == "shop_owner" {
		var err error
		hasShop, err = s.repo.HasShop(ctx, user.ID)
		if err != nil {
			return nil, fmt.Errorf("check has shop: %w", err)
		}
	}

	accessToken, err := GenerateAccessToken(
		s.cfg.JWTSecret,
		s.cfg.AccessTokenTTL,
		user.ID,
		user.Email,
		role,
		user.IsProfileComplete,
	)
	if err != nil {
		return nil, fmt.Errorf("generate access token: %w", err)
	}

	rawRefresh, hashRefresh, err := newRefreshToken(
		s.cfg.JWTSecret,
		s.cfg.RefreshTokenTTL,
		user.ID,
		user.Email,
		role,
	)
	if err != nil {
		return nil, err
	}

	if _, err = s.repo.CreateSession(ctx, CreateSessionParams{
		UserID:    user.ID,
		TokenHash: hashRefresh,
		ExpiresAt: time.Now().Add(s.cfg.RefreshTokenTTL),
	}); err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}

	return &CallbackResult{
		AccessToken:  accessToken,
		RefreshToken: rawRefresh,
		Role:         role,
		User:         user,
		HasShop:      hasShop,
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

func (s *service) createUserWithRetry(ctx context.Context, params CreateUserWithAccountParams, maxAttempts int) (*User, error) {
	base := params.Username
	for attempt := range maxAttempts {
		if attempt > 0 {
			params.Username = fmt.Sprintf("%s_%s", base, randomSuffix(4))
		}
		user, err := s.repo.CreateUserWithAuthAccount(ctx, params)
		if err == nil {
			return user, nil
		}
		if isUniqueViolation(err, "users_username_key") && attempt < maxAttempts-1 {
			continue
		}
		if isUniqueViolation(err, "users_username_key") {
			return nil, ErrUsernameTaken
		}
		return nil, fmt.Errorf("create user with auth account: %w", err)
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

func newRefreshToken(secret string, ttl time.Duration, userID uuid.UUID, email, role string) (raw, hash string, err error) {
	raw, err = GenerateRefreshToken(secret, ttl, userID, email, role)
	if err != nil {
		return "", "", fmt.Errorf("generate refresh token: %w", err)
	}
	return raw, HashToken(raw), nil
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
