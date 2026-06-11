package technician

import (
	"context"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/email"
)

const emailVerifyTokenTTL = 24 * time.Hour

type emailVerifyClaims struct {
	UserID   uuid.UUID `json:"user_id"`
	NewEmail string    `json:"new_email"`
	jwt.RegisteredClaims
}

type Service interface {
	CreateTechnician(ctx context.Context, ownerID uuid.UUID, input CreateTechnicianInput) (*TechnicianInfo, error)
	ListTechnicians(ctx context.Context, ownerID uuid.UUID) ([]TechnicianInfo, error)
	GetTechnician(ctx context.Context, ownerID, techID uuid.UUID) (*TechnicianInfo, error)
	UpdateTechnician(ctx context.Context, ownerID, techID uuid.UUID, input PatchTechnicianInput) error
	DeleteTechnician(ctx context.Context, ownerID, techID uuid.UUID) error
}

type service struct {
	repo   Repository
	mailer *email.Mailer
	auth   *config.AuthConfig
	srv    *config.ServerConfig
	logger *zap.Logger
}

func NewService(
	repo Repository,
	mailer *email.Mailer,
	auth *config.AuthConfig,
	srv *config.ServerConfig,
	logger *zap.Logger,
) Service {
	return &service{repo: repo, mailer: mailer, auth: auth, srv: srv, logger: logger}
}

func (s *service) resolveApprovedShop(ctx context.Context, ownerID uuid.UUID) (uuid.UUID, error) {
	shopID, status, hasShop, err := s.repo.GetShopState(ctx, ownerID)
	if err != nil {
		return uuid.Nil, err
	}
	if !hasShop {
		return uuid.Nil, ErrShopNotFound
	}
	if status != "approved" {
		return uuid.Nil, ErrShopNotApproved
	}
	return shopID, nil
}

func (s *service) CreateTechnician(ctx context.Context, ownerID uuid.UUID, input CreateTechnicianInput) (*TechnicianInfo, error) {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	if err := validateSchedule(input.Schedule); err != nil {
		return nil, err
	}
	if input.Email != "" {
		taken, err := s.repo.CheckEmailExists(ctx, input.Email, uuid.Nil)
		if err != nil {
			return nil, err
		}
		if taken {
			return nil, ErrEmailTaken
		}
	}
	input.ShopID = shopID
	info, err := s.repo.CreateTechnician(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("create technician: %w", err)
	}
	if input.Email != "" {
		s.sendEmailVerification(info.UserID, info.FullName, input.Email)
	}
	return info, nil
}

func (s *service) ListTechnicians(ctx context.Context, ownerID uuid.UUID) ([]TechnicianInfo, error) {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	items, err := s.repo.ListTechnicians(ctx, shopID)
	if err != nil {
		return nil, fmt.Errorf("list technicians: %w", err)
	}
	return items, nil
}

func (s *service) GetTechnician(ctx context.Context, ownerID, techID uuid.UUID) (*TechnicianInfo, error) {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	info, err := s.repo.GetTechnician(ctx, techID, shopID)
	if err != nil {
		return nil, err
	}
	return info, nil
}

func (s *service) UpdateTechnician(ctx context.Context, ownerID, techID uuid.UUID, input PatchTechnicianInput) error {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return err
	}
	if input.Schedule != nil {
		if err := validateSchedule(*input.Schedule); err != nil {
			return err
		}
	}
	var tech *TechnicianInfo
	if input.Email != nil {
		tech, err = s.repo.GetTechnician(ctx, techID, shopID)
		if err != nil {
			return err
		}
		taken, err := s.repo.CheckEmailExists(ctx, *input.Email, tech.UserID)
		if err != nil {
			return err
		}
		if taken {
			return ErrEmailTaken
		}
	}
	if err := s.repo.UpdateTechnician(ctx, techID, shopID, input); err != nil {
		return err
	}
	if input.Email != nil {
		s.sendEmailVerification(tech.UserID, tech.FullName, *input.Email)
	}
	return nil
}

func (s *service) sendEmailVerification(userID uuid.UUID, fullName, emailAddr string) {
	token, err := s.generateEmailVerifyToken(userID, emailAddr)
	if err != nil {
		s.logger.Error("failed to generate email verify token", zap.Error(err))
		return
	}
	verifyURL := fmt.Sprintf("%s/profile/verify-email?token=%s", s.srv.FrontendURL, token)
	body := fmt.Sprintf(`
<p>Hi %s,</p>
<p>Please verify the email address for your technician account:</p>
<p><a href="%s">Verify Email Address</a></p>
<p>This link expires in 24 hours.</p>`, fullName, verifyURL)
	go func() {
		if err := s.mailer.Send([]string{emailAddr}, "Verify your email address", body); err != nil {
			s.logger.Error("failed to send email verification",
				zap.String("user_id", userID.String()),
				zap.Error(err),
			)
		}
	}()
}

func (s *service) generateEmailVerifyToken(userID uuid.UUID, emailAddr string) (string, error) {
	now := time.Now()
	claims := emailVerifyClaims{
		UserID:   userID,
		NewEmail: emailAddr,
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

func (s *service) DeleteTechnician(ctx context.Context, ownerID, techID uuid.UUID) error {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return err
	}
	return s.repo.DeleteTechnician(ctx, techID, shopID)
}

func validateSchedule(entries []ScheduleInput) error {
	for _, e := range entries {
		if e.DayOfWeek < 0 || e.DayOfWeek > 6 {
			return &ValidationError{Msg: fmt.Sprintf("day_of_week %d must be 0 (Sun) to 6 (Sat)", e.DayOfWeek)}
		}
		if !e.IsOff {
			if e.StartTime == "" || e.EndTime == "" {
				return &ValidationError{Msg: fmt.Sprintf("start_time and end_time are required for day %d", e.DayOfWeek)}
			}
			if e.StartTime >= e.EndTime {
				return &ValidationError{Msg: fmt.Sprintf("start_time must be before end_time for day %d", e.DayOfWeek)}
			}
		}
	}
	return nil
}
