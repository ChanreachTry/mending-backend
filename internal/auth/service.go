package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ChanreachTry/mending-backend/internal/auth/provider"
	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/db/sqlc"
)

type Service interface {
	HandleGoogleCallback(ctx context.Context, code string) (*OAuthCallbackResult, error)
	CompleteProfile(ctx context.Context, input OnboardingInput) (*OAuthCallbackResult, error)
	RefreshAccessToken(ctx context.Context, refreshToken string) (*TokenRefreshResult, error)
	Logout(ctx context.Context, refreshToken string) error
	LogoutAll(ctx context.Context, userID uuid.UUID) error
}

type service struct {
	repo     Repository
	registry *provider.Registry
	cfg      *config.AuthConfig
}

func NewService(repo Repository, registry *provider.Registry, cfg *config.AuthConfig) Service {
	return &service{
		repo:     repo,
		registry: registry,
		cfg:      cfg,
	}
}

func (s *service) HandleGoogleCallback(ctx context.Context, code string) (*OAuthCallbackResult, error) {
	googleProvider, err := s.registry.Get("google")
	if err != nil {
		return nil, fmt.Errorf("get google provider: %w", err)
	}

	userInfo, err := googleProvider.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("exchange google code: %w", err)
	}

	existing, err := s.repo.GetAuthAccountByProvider(ctx, sqlc.GetAuthAccountByProviderParams{
		Provider:       "google",
		ProviderUserID: userInfo.ProviderUserID,
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("check existing auth account: %w", err)
	}

	if existing != nil {
		user, err := s.repo.GetUserByID(ctx, existing.UserID)
		if err != nil {
			return nil, fmt.Errorf("get existing user: %w", err)
		}

		roles, err := s.repo.GetUserRoles(ctx, user.ID)
		if err != nil {
			return nil, fmt.Errorf("get user roles: %w", err)
		}

		return s.issueTokens(ctx, user, roles)
	}

	existingUser, err := s.repo.GetUserByEmail(ctx, userInfo.Email)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("check existing email: %w", err)
	}

	if existingUser != nil {
		_, err := s.repo.UpsertAuthAccount(ctx, sqlc.UpsertAuthAccountParams{
			UserID:         existingUser.ID,
			Provider:       "google",
			ProviderUserID: userInfo.ProviderUserID,
		})
		if err != nil {
			return nil, fmt.Errorf("upsert auth account: %w", err)
		}

		roles, err := s.repo.GetUserRoles(ctx, existingUser.ID)
		if err != nil {
			return nil, fmt.Errorf("get user roles: %w", err)
		}

		return s.issueTokens(ctx, existingUser, roles)
	}

	return &OAuthCallbackResult{
		PendingUser: &PendingUser{
			ProviderUserID: userInfo.ProviderUserID,
			Email:          userInfo.Email,
			EmailVerified:  userInfo.EmailVerified,
			FirstName:      userInfo.FirstName,
			LastName:       userInfo.LastName,
			Picture:        userInfo.Picture,
			Provider:       "google",
		},
	}, nil
}

func (s *service) CompleteProfile(ctx context.Context, input OnboardingInput) (*OAuthCallbackResult, error) {
	user, err := s.repo.UpsertUser(ctx, sqlc.UpsertUserParams{
		FirstName:       input.FirstName,
		LastName:        input.LastName,
		Username:        input.Username,
		Email:           input.Email,
		EmailVerified:   input.EmailVerified,
		PhoneNumber:     input.PhoneNumber,
		ProfileImageUrl: input.Picture,
		ProfileComplete: true,
	})
	if err != nil {
		return nil, fmt.Errorf("create user: %w", err)
	}

	_, err = s.repo.UpsertAuthAccount(ctx, sqlc.UpsertAuthAccountParams{
		UserID:         user.ID,
		Provider:       input.Provider,
		ProviderUserID: input.ProviderUserID,
	})
	if err != nil {
		return nil, fmt.Errorf("link auth account: %w", err)
	}

	role, err := s.repo.GetRoleByName(ctx, "customer")
	if err != nil {
		return nil, fmt.Errorf("get default role: %w", err)
	}

	if err := s.repo.AssignRoleToUser(ctx, user.ID, role.ID); err != nil {
		return nil, fmt.Errorf("assign default role: %w", err)
	}

	// 4. Issue tokens
	roles, err := s.repo.GetUserRoles(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("get user roles: %w", err)
	}

	return s.issueTokens(ctx, user, roles)
}

func (s *service) RefreshAccessToken(ctx context.Context, rawRefreshToken string) (*TokenRefreshResult, error) {
	// 1. Hash the raw token and look it up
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

	roleNames := roleNamesToStrings(roles)
	accessToken, err := GenerateAccessToken(
		s.cfg.JWTSecret,
		s.cfg.AccessTokenTTL,
		result.User.ID,
		result.User.Email,
		roleNames,
		result.User.ProfileComplete,
	)
	if err != nil {
		return nil, fmt.Errorf("generate access token: %w", err)
	}

	refreshResult := &TokenRefreshResult{AccessToken: accessToken}

	if time.Until(result.Session.ExpiresAt) < s.cfg.RefreshTokenRenewBefore {
		newRaw, newHash, err := generateAndHashToken()
		if err != nil {
			return nil, err
		}

		if err := s.repo.DeleteSession(ctx, hash); err != nil {
			return nil, fmt.Errorf("delete old session: %w", err)
		}

		_, err = s.repo.CreateSession(ctx, sqlc.CreateSessionParams{
			UserID:    result.User.ID,
			TokenHash: newHash,
			ExpiresAt: time.Now().Add(s.cfg.RefreshTokenDuration),
		})
		if err != nil {
			return nil, fmt.Errorf("create rotated session: %w", err)
		}

		refreshResult.RefreshToken = newRaw
	}

	return refreshResult, nil
}

func (s *service) Logout(ctx context.Context, rawRefreshToken string) error {
	hash := HashToken(rawRefreshToken)
	if err := s.repo.DeleteSession(ctx, hash); err != nil {
		return fmt.Errorf("logout: %w", err)
	}
	return nil
}

func (s *service) LogoutAll(ctx context.Context, userID string) error {
	if err := s.repo.DeleteAllUserSessions(ctx, userID); err != nil {
		return fmt.Errorf("logout all: %w", err)
	}
	return nil
}

func (s *service) issueTokens(ctx context.Context, user *User, roles []Role) (*OAuthCallbackResult, error) {
	roleNames := roleNamesToStrings(roles)

	accessToken, err := GenerateAccessToken(
		s.cfg.JWTSecret,
		s.cfg.AccessTokenTTL,
		user.ID,
		user.Email,
		roleNames,
		user.ProfileComplete,
	)
	if err != nil {
		return nil, fmt.Errorf("generate access token: %w", err)
	}

	rawRefresh, hashRefresh, err := generateAndHashToken()
	if err != nil {
		return nil, err
	}

	_, err = s.repo.CreateSession(ctx, sqlc.CreateSessionParams{
		UserID:    user.ID,
		TokenHash: hashRefresh,
		ExpiresAt: time.Now().Add(s.cfg.RefreshTokenDuration),
	})
	if err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}

	return &OAuthCallbackResult{
		User:         user,
		AccessToken:  accessToken,
		RefreshToken: rawRefresh,
	}, nil
}

func generateAndHashToken() (raw, hash string, err error) {
	raw, err = GenerateRefreshToken()
	if err != nil {
		return "", "", fmt.Errorf("generate refresh token: %w", err)
	}
	return raw, HashToken(raw), nil
}

func roleNamesToStrings(roles []Role) []string {
	names := make([]string, len(roles))
	for i, r := range roles {
		names[i] = r.Name
	}
	return names
}
