package profile

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"

	"github.com/ChanreachTry/mending-backend/internal/auth"
	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/db/sqlc"
	"github.com/ChanreachTry/mending-backend/internal/email"
	"github.com/ChanreachTry/mending-backend/internal/notification"
	"github.com/ChanreachTry/mending-backend/internal/validation"
)

// sessionRevokedEvent is a push-only signal, not a persisted notification —
// it tells any other open tab/device for this account to log itself out
// immediately, instead of waiting up to passwordChangeCacheTTL
// (see middleware.RequireAuth) for the next request to be rejected server-side.
const sessionRevokedEvent = "session_revoked"

const emailVerifyTokenTTL = 24 * time.Hour

type emailVerifyClaims struct {
	UserID   uuid.UUID `json:"user_id"`
	NewEmail string    `json:"new_email"`
	jwt.RegisteredClaims
}

type Service interface {
	GetProfile(ctx context.Context, userID uuid.UUID) (*Profile, error)
	UpdateProfile(ctx context.Context, input UpdateProfileInput) (*Profile, error)
	RequestEmailChange(ctx context.Context, input ChangeEmailInput) error
	RemoveEmail(ctx context.Context, userID uuid.UUID) (*Profile, error)
	ResendEmailVerification(ctx context.Context, userID uuid.UUID) error
	VerifyEmail(ctx context.Context, token string) error
	ChangePassword(ctx context.Context, input ChangePasswordInput) error

	CreateAddress(ctx context.Context, input CreateAddressInput) (*Address, error)
	ListAddresses(ctx context.Context, userID uuid.UUID) ([]*Address, error)
	GetAddress(ctx context.Context, id, userID uuid.UUID) (*Address, error)
	UpdateAddress(ctx context.Context, input UpdateAddressInput) (*Address, error)
	SetDefaultAddress(ctx context.Context, id, userID uuid.UUID) error
	DeleteAddress(ctx context.Context, id, userID uuid.UUID) error
}

type service struct {
	repo    Repository
	authSvc auth.Service
	mailer  *email.Mailer
	auth    *config.AuthConfig
	srv     *config.ServerConfig
	hub     *notification.Hub
	logger  *zap.Logger
}

func NewService(
	repo Repository,
	authSvc auth.Service,
	mailer *email.Mailer,
	authCfg *config.AuthConfig,
	srv *config.ServerConfig,
	hub *notification.Hub,
	logger *zap.Logger,
) Service {
	return &service{repo: repo, authSvc: authSvc, mailer: mailer, auth: authCfg, srv: srv, hub: hub, logger: logger}
}

func (s *service) GetProfile(ctx context.Context, userID uuid.UUID) (*Profile, error) {
	p, err := s.repo.GetUserByID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("get profile: %w", err)
	}
	return p, nil
}

func (s *service) UpdateProfile(ctx context.Context, input UpdateProfileInput) (*Profile, error) {
	p, err := s.repo.UpdateProfile(ctx, sqlc.UpdateUserProfileParams{
		ID:              input.UserID,
		FullName:        input.FullName,
		Username:        input.Username,
		PhoneNumber:     toNullText(input.PhoneNumber),
		ProfileImageUrl: toNullText(input.ProfileImageURL),
	})
	if err != nil {
		if isUniqueViolation(err, "users_username_key") {
			return nil, ErrUsernameTaken
		}
		return nil, fmt.Errorf("update profile: %w", err)
	}
	return p, nil
}

func (s *service) RequestEmailChange(ctx context.Context, input ChangeEmailInput) error {
	current, err := s.repo.GetUserByID(ctx, input.UserID)
	if err != nil {
		return fmt.Errorf("get user: %w", err)
	}

	if current.Email == input.NewEmail {
		return ErrSameEmail
	}

	existing, err := s.repo.GetUserByEmail(ctx, input.NewEmail)
	if err != nil {
		return fmt.Errorf("check email: %w", err)
	}
	if existing != nil && existing.ID != input.UserID {
		return ErrEmailInUse
	}

	// Apply the new email immediately (so it's visible right away, e.g. if
	// the technician mistyped it and needs to fix it again) and mark it
	// unverified; UpdateUserEmail flips is_email_verified back to false in
	// the same statement. The emailed link below only confirms ownership.
	if _, err := s.repo.UpdateEmail(ctx, input.UserID, input.NewEmail); err != nil {
		return fmt.Errorf("update email: %w", err)
	}

	s.sendEmailVerificationLink(input.UserID, current.FullName, input.NewEmail)
	return nil
}

// RemoveEmail clears the account's email (e.g. a technician who no longer
// wants to receive email notifications). UpdateEmail resets
// is_email_verified back to false in the same statement, same as a normal
// email change.
func (s *service) RemoveEmail(ctx context.Context, userID uuid.UUID) (*Profile, error) {
	current, err := s.repo.GetUserByID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("get user: %w", err)
	}
	if current.Email == "" {
		return nil, ErrNoEmailOnFile
	}

	p, err := s.repo.UpdateEmail(ctx, userID, "")
	if err != nil {
		return nil, fmt.Errorf("remove email: %w", err)
	}
	return p, nil
}

func (s *service) ResendEmailVerification(ctx context.Context, userID uuid.UUID) error {
	current, err := s.repo.GetUserByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("get user: %w", err)
	}
	if current.Email == "" {
		return ErrNoEmailOnFile
	}
	if current.IsEmailVerified {
		return ErrEmailAlreadyVerified
	}

	s.sendEmailVerificationLink(userID, current.FullName, current.Email)
	return nil
}

func (s *service) VerifyEmail(ctx context.Context, token string) error {
	claims, err := s.parseEmailVerifyToken(token)
	if err != nil {
		return ErrInvalidToken
	}

	// The email itself was already applied when the change was requested
	// (see RequestEmailChange). Guard against a stale link: if the address
	// has since changed again, this token no longer matches what's on file.
	current, err := s.repo.GetUserByID(ctx, claims.UserID)
	if err != nil {
		return fmt.Errorf("get user: %w", err)
	}
	if current.Email != claims.NewEmail {
		return ErrInvalidToken
	}

	if err := s.repo.MarkEmailVerified(ctx, claims.UserID); err != nil {
		return fmt.Errorf("mark email verified: %w", err)
	}

	return nil
}

func (s *service) ChangePassword(ctx context.Context, input ChangePasswordInput) error {
	account, err := s.repo.GetLocalAccount(ctx, input.UserID)
	if err != nil {
		return fmt.Errorf("get local account: %w", err)
	}
	if account == nil {
		return ErrNoLocalAccount
	}

	if err := bcrypt.CompareHashAndPassword([]byte(account.PasswordHash), []byte(input.CurrentPassword)); err != nil {
		return ErrInvalidPassword
	}

	if err := validation.ValidatePassword(input.NewPassword); err != nil {
		return err
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(input.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}

	if err := s.repo.UpdatePassword(ctx, input.UserID, string(hash)); err != nil {
		return err
	}

	if err := s.authSvc.LogoutAll(ctx, input.UserID); err != nil {
		s.logger.Warn("failed to revoke sessions after password change",
			zap.String("user_id", input.UserID.String()), zap.Error(err))
	}

	go s.hub.Publish(input.UserID, notification.Event{Role: input.Role, Type: sessionRevokedEvent})

	return nil
}

func (s *service) CreateAddress(ctx context.Context, input CreateAddressInput) (*Address, error) {
	addr, err := s.repo.CreateAddress(ctx, sqlc.CreateCustomerAddressParams{
		UserID:      input.UserID,
		Label:       input.Label,
		AddressLine: input.AddressLine,
		Longitude:   input.Longitude,
		Latitude:    input.Latitude,
		IsDefault:   false,
	})
	if err != nil {
		return nil, fmt.Errorf("create address: %w", err)
	}

	if input.IsDefault {
		if err := s.repo.SetDefaultAddress(ctx, addr.ID, input.UserID); err != nil {
			return nil, fmt.Errorf("set default address: %w", err)
		}
		addr.IsDefault = true
	}

	return addr, nil
}

func (s *service) ListAddresses(ctx context.Context, userID uuid.UUID) ([]*Address, error) {
	return s.repo.ListAddresses(ctx, userID)
}

func (s *service) GetAddress(ctx context.Context, id, userID uuid.UUID) (*Address, error) {
	return s.repo.GetAddress(ctx, id, userID)
}

func (s *service) UpdateAddress(ctx context.Context, input UpdateAddressInput) (*Address, error) {
	addr, err := s.repo.UpdateAddress(ctx, sqlc.UpdateCustomerAddressParams{
		ID:          input.ID,
		UserID:      input.UserID,
		Label:       input.Label,
		AddressLine: input.AddressLine,
		Longitude:   input.Longitude,
		Latitude:    input.Latitude,
	})
	if err != nil {
		return nil, err
	}

	if input.IsDefault != nil {
		if *input.IsDefault && !addr.IsDefault {
			if err := s.repo.SetDefaultAddress(ctx, addr.ID, input.UserID); err != nil {
				return nil, fmt.Errorf("set default address: %w", err)
			}
			addr.IsDefault = true
		}

		if !*input.IsDefault && addr.IsDefault {
			if err := s.repo.UnsetDefaultAddress(ctx, addr.ID, input.UserID); err != nil {
				return nil, fmt.Errorf("unset default address: %w", err)
			}
			addr.IsDefault = false
		}
	}

	return addr, nil
}

func (s *service) SetDefaultAddress(ctx context.Context, id, userID uuid.UUID) error {
	if _, err := s.repo.GetAddress(ctx, id, userID); err != nil {
		return err
	}
	return s.repo.SetDefaultAddress(ctx, id, userID)
}

func (s *service) DeleteAddress(ctx context.Context, id, userID uuid.UUID) error {
	if _, err := s.repo.GetAddress(ctx, id, userID); err != nil {
		return err
	}
	return s.repo.DeleteAddress(ctx, id, userID)
}

func (s *service) sendEmailVerificationLink(userID uuid.UUID, fullName, targetEmail string) {
	token, err := s.generateEmailVerifyToken(userID, targetEmail)
	if err != nil {
		s.logger.Error("failed to generate email verify token", zap.Error(err))
		return
	}
	verifyURL := fmt.Sprintf("%s/profile/verify-email?token=%s", s.srv.FrontendURL, token)

	body := template.HTML(fmt.Sprintf(
		`<p>Hi %s,</p><p>Click below to verify your email address:</p>`,
		fullName,
	))
	html, err := email.Render(email.TemplateData{
		Title:        "Verify Your Email Address",
		Subtitle:     "Confirm your email address",
		Body:         body,
		InfoNote:     "This link expires in 24 hours. If you did not request this, you can safely ignore this email.",
		CTALabel:     "Verify Email Address",
		CTAURL:       verifyURL,
		AssetBaseURL: s.srv.FrontendURL,
	})
	if err != nil {
		s.logger.Error("failed to render email verification template", zap.Error(err))
		return
	}

	go func() {
		if err := s.mailer.SendThreaded([]string{targetEmail}, "Verify your email address", html, "email-verify-"+userID.String()); err != nil {
			s.logger.Error("failed to send email verification",
				zap.String("user_id", userID.String()),
				zap.Error(err),
			)
		}
	}()
}

func (s *service) generateEmailVerifyToken(userID uuid.UUID, newEmail string) (string, error) {
	now := time.Now()
	claims := emailVerifyClaims{
		UserID:   userID,
		NewEmail: newEmail,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(emailVerifyTokenTTL)),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString([]byte(s.auth.JWTSecret))
	if err != nil {
		return "", fmt.Errorf("sign token: %w", err)
	}
	return signed, nil
}

func (s *service) parseEmailVerifyToken(tokenString string) (*emailVerifyClaims, error) {
	token, err := jwt.ParseWithClaims(tokenString, &emailVerifyClaims{}, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, jwt.ErrSignatureInvalid
		}
		return []byte(s.auth.JWTSecret), nil
	})
	if err != nil {
		return nil, err
	}
	claims, ok := token.Claims.(*emailVerifyClaims)
	if !ok || !token.Valid {
		return nil, errors.New("invalid token claims")
	}
	return claims, nil
}

func toNullText(s string) pgtype.Text {
	if s == "" {
		return pgtype.Text{Valid: false}
	}
	return pgtype.Text{String: s, Valid: true}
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
	return strings.Contains(err.Error(), constraint)
}
