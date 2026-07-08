package technician

import (
	"context"
	"fmt"
	"html/template"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/auth"
	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/email"
	"github.com/ChanreachTry/mending-backend/internal/notification"
	"github.com/ChanreachTry/mending-backend/internal/storage"
	"github.com/ChanreachTry/mending-backend/internal/validation"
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
	ResendEmailVerification(ctx context.Context, ownerID, techID uuid.UUID) error
	DeleteTechnician(ctx context.Context, ownerID, techID uuid.UUID) error
}

type service struct {
	repo    Repository
	authSvc auth.Service
	mailer  *email.Mailer
	auth    *config.AuthConfig
	srv     *config.ServerConfig
	store   storage.Storage
	hub     *notification.Hub
	logger  *zap.Logger
}

func NewService(
	repo Repository,
	authSvc auth.Service,
	mailer *email.Mailer,
	authCfg *config.AuthConfig,
	srv *config.ServerConfig,
	store storage.Storage,
	hub *notification.Hub,
	logger *zap.Logger,
) Service {
	return &service{repo: repo, authSvc: authSvc, mailer: mailer, auth: authCfg, srv: srv, store: store, hub: hub, logger: logger}
}

func (s *service) notify(userID uuid.UUID, event notification.Event) {
	if err := s.repo.CreateNotification(context.Background(), userID, event.Role, event.Type, event.Title, event.Body, event.Metadata); err != nil {
		s.logger.Error("failed to persist notification",
			zap.String("user_id", userID.String()),
			zap.String("type", event.Type),
			zap.Error(err),
		)
	}
	go s.hub.Publish(userID, event)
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
	if err := validateTechnicianFields(&input); err != nil {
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
	if err := validateOptionalTechnicianFields(&input); err != nil {
		return err
	}
	if input.Schedule != nil {
		if err := validateSchedule(*input.Schedule); err != nil {
			return err
		}
	}
	var techInfo *TechnicianInfo
	if input.Email != nil || input.ProfileImageURL != nil || input.Password != nil {
		techInfo, err = s.repo.GetTechnician(ctx, techID, shopID)
		if err != nil {
			return err
		}
	}

	// emailChange is nil when no email change was requested, non-nil
	// (including a pointer to "") when the owner set, changed, or cleared
	// it. This is handled via a dedicated UpdateTechnicianEmail call below,
	// not through the generic PatchTechnicianUser/COALESCE patch — COALESCE
	// can only mean "leave unchanged" for a NULL param, so it can never
	// express "clear this field to empty" the way an explicit call can.
	var emailChange *string
	if input.Email != nil {
		if *input.Email == techInfo.Email {
			input.Email = nil
		} else {
			if *input.Email != "" {
				taken, err := s.repo.CheckEmailExists(ctx, *input.Email, techInfo.UserID)
				if err != nil {
					return err
				}
				if taken {
					return ErrEmailTaken
				}
			}
			emailChange = input.Email
			input.Email = nil
		}
	}

	var oldProfileImageURL string
	if input.ProfileImageURL != nil {
		oldProfileImageURL = techInfo.ProfileImageURL
	}
	resettingPassword := input.Password != nil

	if err := s.repo.UpdateTechnician(ctx, techID, shopID, input); err != nil {
		return err
	}
	s.deleteStoredImage(ctx, oldProfileImageURL)

	// An owner resetting a technician's password is an administrative action
	// on someone else's account, not the technician proving their own
	// identity — the old password is being invalidated by a third party, so
	// any existing session under it should be killed immediately. Mirrors
	// profile.Service.ChangePassword's self-service flow: revoke server-side,
	// then push session_revoked so any already-open tab/device signs out
	// immediately instead of waiting out its access token.
	if resettingPassword {
		if err := s.authSvc.LogoutAll(ctx, techInfo.UserID); err != nil {
			s.logger.Warn("failed to revoke technician sessions after password reset",
				zap.String("user_id", techInfo.UserID.String()), zap.Error(err))
		}
		go s.hub.Publish(techInfo.UserID, notification.Event{Role: "technician", Type: "session_revoked"})
	}

	if emailChange != nil {
		if err := s.repo.UpdateTechnicianEmail(ctx, techInfo.UserID, *emailChange); err != nil {
			return fmt.Errorf("update technician email: %w", err)
		}
		if *emailChange != "" {
			s.sendEmailVerification(techInfo.UserID, techInfo.FullName, *emailChange)
			s.notify(techInfo.UserID, notification.Event{
				Role:  "technician",
				Type:  "email_updated",
				Title: "Email Updated",
				Body:  "Your shop owner updated the email address on your account. Check your inbox to verify it.",
			})
		} else {
			s.notify(techInfo.UserID, notification.Event{
				Role:  "technician",
				Type:  "email_removed",
				Title: "Email Removed",
				Body:  "Your shop owner removed the email address from your account. You will no longer receive email notifications.",
			})
		}
	}
	return nil
}

// ResendEmailVerification lets a shop owner re-send the verification link
// for one of their technician's email addresses.
func (s *service) ResendEmailVerification(ctx context.Context, ownerID, techID uuid.UUID) error {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return err
	}
	techInfo, err := s.repo.GetTechnician(ctx, techID, shopID)
	if err != nil {
		return err
	}
	if techInfo.Email == "" {
		return ErrNoEmailOnFile
	}
	if techInfo.IsEmailVerified {
		return ErrEmailAlreadyVerified
	}

	s.sendEmailVerification(techInfo.UserID, techInfo.FullName, techInfo.Email)
	return nil
}

func (s *service) sendEmailVerification(userID uuid.UUID, fullName, emailAddr string) {
	token, err := s.generateEmailVerifyToken(userID, emailAddr)
	if err != nil {
		s.logger.Error("failed to generate email verify token", zap.Error(err))
		return
	}
	verifyURL := fmt.Sprintf("%s/profile/verify-email?token=%s", s.srv.FrontendURL, token)

	body := template.HTML(fmt.Sprintf(
		`<p>Hi %s,</p><p>Please verify the email address for your technician account:</p>`,
		fullName,
	))

	html, err := email.Render(email.TemplateData{
		Title:        "Verify Your Email Address",
		Subtitle:     "Confirm the email address for your technician account",
		Body:         body,
		InfoNote:     "This link expires in 24 hours.",
		CTALabel:     "Verify Email Address",
		CTAURL:       verifyURL,
		AssetBaseURL: s.srv.FrontendURL,
	})
	if err != nil {
		s.logger.Error("failed to render email verification template", zap.Error(err))
		return
	}

	go func() {
		if err := s.mailer.SendThreaded([]string{emailAddr}, "Verify your email address", html, "email-verify-"+userID.String()); err != nil {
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
	techInfo, err := s.repo.GetTechnician(ctx, techID, shopID)
	if err != nil {
		return err
	}
	if err := s.repo.DeleteTechnician(ctx, techID, shopID); err != nil {
		return err
	}

	if err := s.authSvc.LogoutAll(ctx, techInfo.UserID); err != nil {
		s.logger.Warn("failed to revoke technician sessions after deactivation",
			zap.String("user_id", techInfo.UserID.String()), zap.Error(err))
	}
	// requireAuth's own is_active check (see middleware.PasswordChangeChecker)
	// catches this within one cache TTL window regardless, but push a live
	// event too so an already-open tab signs out immediately instead of
	// waiting on that. Distinct type from "session_revoked" so the
	// frontend can show accurate wording instead of implying a password
	// change.
	go s.hub.Publish(techInfo.UserID, notification.Event{Role: "technician", Type: "account_deactivated"})
	return nil
}

func (s *service) deleteStoredImage(ctx context.Context, url string) {
	if url == "" {
		return
	}
	if err := s.store.DeleteByURL(ctx, url); err != nil {
		s.logger.Warn("failed to delete replaced image from storage", zap.String("url", url), zap.Error(err))
	}
}

func validateSchedule(entries []ScheduleInput) error {
	seen := make(map[int16]bool, len(entries))
	for _, e := range entries {
		if err := validation.ValidateDayOfWeek(e.DayOfWeek); err != nil {
			return err
		}
		if seen[e.DayOfWeek] {
			return &validation.ValidationError{Message: fmt.Sprintf("day of week %d is duplicated", e.DayOfWeek)}
		}
		seen[e.DayOfWeek] = true

		if e.IsOff {
			continue
		}
		if err := validation.ValidateTimeRangeLabeled(e.StartTime, e.EndTime, "start time", "end time"); err != nil {
			return err
		}
	}
	return nil
}

func validateTechnicianFields(input *CreateTechnicianInput) error {
	fullName, err := validation.ValidateFullName(input.FullName)
	if err != nil {
		return err
	}
	input.FullName = fullName

	username, err := validation.ValidateUsername(input.Username)
	if err != nil {
		return err
	}
	input.Username = username

	phoneNumber, err := validation.ValidatePhoneNumber(input.PhoneNumber)
	if err != nil {
		return err
	}
	input.PhoneNumber = phoneNumber

	profileImageURL, err := validation.ValidateImageURL(input.ProfileImageURL)
	if err != nil {
		return err
	}
	input.ProfileImageURL = profileImageURL

	if input.Email != "" {
		emailAddr, err := validation.ValidateEmail(input.Email)
		if err != nil {
			return err
		}
		input.Email = emailAddr
	}

	if err := validation.ValidatePassword(input.Password); err != nil {
		return err
	}

	return nil
}

func validateOptionalTechnicianFields(input *PatchTechnicianInput) error {
	if input.FullName != nil {
		v, err := validation.ValidateFullName(*input.FullName)
		if err != nil {
			return err
		}
		input.FullName = &v
	}
	if input.Username != nil {
		v, err := validation.ValidateUsername(*input.Username)
		if err != nil {
			return err
		}
		input.Username = &v
	}
	if input.PhoneNumber != nil {
		v, err := validation.ValidatePhoneNumber(*input.PhoneNumber)
		if err != nil {
			return err
		}
		input.PhoneNumber = &v
	}
	if input.ProfileImageURL != nil {
		v, err := validation.ValidateImageURL(*input.ProfileImageURL)
		if err != nil {
			return err
		}
		input.ProfileImageURL = &v
	}
	if input.Email != nil && *input.Email != "" {
		v, err := validation.ValidateEmail(*input.Email)
		if err != nil {
			return err
		}
		input.Email = &v
	}
	if input.Password != nil {
		if err := validation.ValidatePassword(*input.Password); err != nil {
			return err
		}
	}
	return nil
}
