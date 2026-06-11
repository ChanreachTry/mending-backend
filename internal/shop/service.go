package shop

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/auth"
	"github.com/ChanreachTry/mending-backend/internal/email"
	"github.com/ChanreachTry/mending-backend/internal/notification"
	"github.com/ChanreachTry/mending-backend/internal/validation"
)

// normalizeAndValidateContacts validates each contact's type and applies
// type-appropriate normalization/validation: phone numbers are normalized to
// the canonical +855 form (same rules as the owner's phone_number), while
// email and url contacts are checked for well-formedness without rewriting.
func normalizeAndValidateContacts(contacts []ContactInput) error {
	for i := range contacts {
		value := strings.TrimSpace(contacts[i].Value)
		switch contacts[i].Type {
		case "phone":
			normalized, err := validation.NormalizeCambodiaPhone(value)
			if err != nil {
				return fmt.Errorf("contact %d: %w", i, err)
			}
			value = normalized
		case "email":
			if value == "" || len(value) > 254 {
				return fmt.Errorf("contact %d: email must be between 1 and 254 characters", i)
			}
			if _, err := mail.ParseAddress(value); err != nil {
				return fmt.Errorf("contact %d: invalid email address", i)
			}
		case "url":
			if value == "" || len(value) > 2048 {
				return fmt.Errorf("contact %d: url must be between 1 and 2048 characters", i)
			}
			parsed, err := url.ParseRequestURI(value)
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
				return fmt.Errorf("contact %d: url must be a valid http(s) URL", i)
			}
		default:
			return fmt.Errorf("invalid contact type %q: must be phone, email, or url", contacts[i].Type)
		}
		contacts[i].Value = value
	}
	return nil
}

type Service interface {
	RegisterShop(ctx context.Context, input RegisterShopInput) (*auth.CallbackResult, error)
	RetryRegistration(ctx context.Context, input UpdateShopInput) (*RegistrationResult, error)
	GetShopSummary(ctx context.Context, ownerID uuid.UUID) (*MyShop, error)
	GetRegistrationStatus(ctx context.Context, ownerID uuid.UUID) (*MyRegistration, error)
	GetShopProfile(ctx context.Context, ownerID uuid.UUID) (*ShopProfile, error)
	UpdateShopProfile(ctx context.Context, input UpdateShopInput) error
	ListCategories(ctx context.Context) ([]Category, error)
	DiscoverShops(ctx context.Context) ([]ShopSummaryItem, error)
	GetShopDetails(ctx context.Context, shopID uuid.UUID) (*ShopDetails, error)
	// service management
	CreateService(ctx context.Context, ownerID uuid.UUID, input CreateServiceInput) (*ServiceItem, error)
	ListServices(ctx context.Context, ownerID uuid.UUID) ([]ServiceItem, error)
	UpdateService(ctx context.Context, ownerID, serviceID uuid.UUID, patch PatchServiceInput) error
	DeleteService(ctx context.Context, ownerID, serviceID uuid.UUID) error
}

type service struct {
	repo    Repository
	authSvc auth.Service
	hub     *notification.Hub
	mailer  *email.Mailer
	logger  *zap.Logger
}

func NewService(repo Repository, authSvc auth.Service, hub *notification.Hub, mailer *email.Mailer, logger *zap.Logger) Service {
	return &service{
		repo:    repo,
		authSvc: authSvc,
		hub:     hub,
		mailer:  mailer,
		logger:  logger,
	}
}

func (s *service) ListCategories(ctx context.Context) ([]Category, error) {
	return s.repo.ListCategories(ctx)
}

func (s *service) DiscoverShops(ctx context.Context) ([]ShopSummaryItem, error) {
	return s.repo.DiscoverShops(ctx)
}

func (s *service) GetShopDetails(ctx context.Context, shopID uuid.UUID) (*ShopDetails, error) {
	profile, err := s.repo.GetPublicShopProfile(ctx, shopID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrShopNotFound
		}
		return nil, fmt.Errorf("get shop profile: %w", err)
	}
	services, err := s.repo.ListShopServices(ctx, shopID)
	if err != nil {
		return nil, fmt.Errorf("list shop services: %w", err)
	}
	return &ShopDetails{
		ShopProfile: *profile,
		Services:    services,
	}, nil
}

func (s *service) GetShopSummary(ctx context.Context, ownerID uuid.UUID) (*MyShop, error) {
	shop, err := s.repo.GetMyShop(ctx, ownerID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrShopNotFound
		}
		return nil, fmt.Errorf("get my shop: %w", err)
	}
	return shop, nil
}

func (s *service) GetRegistrationStatus(ctx context.Context, ownerID uuid.UUID) (*MyRegistration, error) {
	reg, err := s.repo.GetMyRegistration(ctx, ownerID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrRegistrationNotFound
		}
		return nil, fmt.Errorf("get my registration: %w", err)
	}
	return reg, nil
}

func (s *service) GetShopProfile(ctx context.Context, ownerID uuid.UUID) (*ShopProfile, error) {
	profile, err := s.repo.GetShopProfile(ctx, ownerID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrShopNotFound
		}
		return nil, fmt.Errorf("get shop profile: %w", err)
	}
	return profile, nil
}

func (s *service) UpdateShopProfile(ctx context.Context, input UpdateShopInput) error {
	if input.ServiceMode != "" {
		switch input.ServiceMode {
		case "in_store", "on_site", "both":
		default:
			return fmt.Errorf("invalid service_mode %q: must be in_store, on_site, or both", input.ServiceMode)
		}
	}
	if input.Contacts != nil {
		for _, c := range *input.Contacts {
			switch c.Type {
			case "phone", "email", "url":
			default:
				return fmt.Errorf("invalid contact type %q: must be phone, email, or url", c.Type)
			}
		}
	}
	if err := s.repo.UpdateShopProfile(ctx, input); err != nil {
		return err
	}
	return nil
}

func (s *service) RegisterShop(ctx context.Context, input RegisterShopInput) (*auth.CallbackResult, error) {
	state, err := s.repo.GetOwnerShopState(ctx, input.UserID)
	if err != nil {
		return nil, fmt.Errorf("check existing shop: %w", err)
	}
	if state.HasShop {
		return nil, ErrShopRegistrationAlreadySubmitted
	}

	switch input.ServiceMode {
	case "in_store", "on_site", "both":
	default:
		return nil, fmt.Errorf("invalid service_mode %q: must be in_store, on_site, or both", input.ServiceMode)
	}
	if err := normalizeAndValidateContacts(input.Contacts); err != nil {
		return nil, err
	}

	current, err := s.repo.GetUserByID(ctx, input.UserID)
	if err != nil {
		return nil, fmt.Errorf("get user: %w", err)
	}
	if input.FullName = strings.TrimSpace(input.FullName); input.FullName == "" {
		input.FullName = current.FullName
	}
	if input.ProfileImageURL == "" {
		input.ProfileImageURL = current.ProfileImageUrl.String
	}

	result, err := s.repo.RegisterShop(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("register shop: %w", err)
	}

	tokenResult, err := s.authSvc.IssueTokensForUser(ctx, input.UserID)
	if err != nil {
		return nil, fmt.Errorf("issue tokens: %w", err)
	}

	s.notifyAdminsOfRegistration(result, false)

	return tokenResult, nil
}

func (s *service) RetryRegistration(ctx context.Context, input UpdateShopInput) (*RegistrationResult, error) {
	state, err := s.repo.GetOwnerShopState(ctx, input.UserID)
	if err != nil {
		return nil, fmt.Errorf("check existing shop: %w", err)
	}
	switch {
	case !state.HasShop:
		return nil, ErrShopNotFound
	case state.ShopStatus == "approved":
		return nil, ErrShopAlreadyRegistered
	case state.ShopStatus == "pending":
		return nil, ErrRegistrationPending
	}

	if input.ServiceMode != "" {
		switch input.ServiceMode {
		case "in_store", "on_site", "both":
		default:
			return nil, fmt.Errorf("invalid service_mode %q: must be in_store, on_site, or both", input.ServiceMode)
		}
	}
	if input.Contacts != nil {
		if err := normalizeAndValidateContacts(*input.Contacts); err != nil {
			return nil, err
		}
	}

	if err := s.repo.UpdateShopProfile(ctx, input); err != nil {
		return nil, fmt.Errorf("update shop profile: %w", err)
	}

	result, err := s.repo.ReRegisterShop(ctx, state.ShopID, input.UserID)
	if err != nil {
		return nil, fmt.Errorf("re-register shop: %w", err)
	}

	s.notifyAdminsOfRegistration(result, true)

	return &result, nil
}

// notifyAdminsOfRegistration pushes a real-time SSE event and emails admins
// about a new (or re-submitted) shop registration awaiting review.
func (s *service) notifyAdminsOfRegistration(result RegistrationResult, resubmission bool) {
	verb := "submitted"
	if resubmission {
		verb = "re-submitted"
	}

	event := notification.Event{
		ID:       result.RegistrationID.String(),
		Type:     "shop_registration",
		Title:    "New Shop Registration",
		Body:     fmt.Sprintf("'%s' has %s a registration request.", result.ShopName, verb),
		Metadata: []byte(fmt.Sprintf(`{"shop_id":%q,"registration_id":%q}`, result.ShopID, result.RegistrationID)),
	}
	for _, admin := range result.AdminUsers {
		s.hub.Publish(admin.ID, event)
	}

	go s.sendAdminEmails(result.AdminUsers, result.ShopName, result.RegistrationID.String())
}

func (s *service) sendAdminEmails(admins []AdminUser, shopName, registrationID string) {
	to := make([]string, 0, len(admins))
	for _, a := range admins {
		if a.Email != "" {
			to = append(to, a.Email)
		}
	}
	if len(to) == 0 {
		return
	}

	subject := "New Shop Registration: " + shopName
	body := fmt.Sprintf(`<p>A new shop registration has been submitted.</p>
<p><strong>Shop Name:</strong> %s</p>
<p><strong>Registration ID:</strong> %s</p>
<p>Please review it in the admin panel.</p>`, shopName, registrationID)

	if err := s.mailer.Send(to, subject, body); err != nil {
		s.logger.Error("failed to send admin notification email", zap.Error(err))
	}
}

func (s *service) CreateService(ctx context.Context, ownerID uuid.UUID, input CreateServiceInput) (*ServiceItem, error) {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	input.ShopID = shopID
	if err := validateServiceFields(ServiceFields{
		Name:              input.Name,
		PricingMode:       input.PricingMode,
		MinPrice:          input.MinPrice,
		MaxPrice:          input.MaxPrice,
		ServiceType:       input.ServiceType,
		ServiceMode:       input.ServiceMode,
		EstimatedDuration: input.EstimatedDuration,
	}); err != nil {
		return nil, err
	}
	item, err := s.repo.CreateService(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("create service: %w", err)
	}
	return item, nil
}

func (s *service) ListServices(ctx context.Context, ownerID uuid.UUID) ([]ServiceItem, error) {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	items, err := s.repo.ListShopServices(ctx, shopID)
	if err != nil {
		return nil, fmt.Errorf("list services: %w", err)
	}
	return items, nil
}

func (s *service) UpdateService(ctx context.Context, ownerID, serviceID uuid.UUID, patch PatchServiceInput) error {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return err
	}

	current, err := s.repo.GetService(ctx, serviceID, shopID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, ErrServiceNotFound) {
			return ErrServiceNotFound
		}
		return fmt.Errorf("fetch current service: %w", err)
	}

	merged := UpdateServiceInput{
		ServiceID:         serviceID,
		ShopID:            shopID,
		CategoryID:        current.CategoryID,
		Name:              current.Name,
		Description:       current.Description,
		PricingMode:       current.PricingMode,
		MinPrice:          current.MinPrice,
		MaxPrice:          current.MaxPrice,
		ServiceType:       current.ServiceType,
		ServiceMode:       current.ServiceMode,
		EstimatedDuration: current.EstimatedDuration,
	}
	if patch.CategoryID != nil {
		merged.CategoryID = *patch.CategoryID
	}
	if patch.Name != nil {
		merged.Name = *patch.Name
	}
	if patch.Description != nil {
		merged.Description = *patch.Description
	}
	if patch.PricingMode != nil {
		merged.PricingMode = *patch.PricingMode
	}
	if patch.MinPrice != nil {
		merged.MinPrice = *patch.MinPrice
	}
	if patch.MaxPrice != nil {
		merged.MaxPrice = patch.MaxPrice
	}
	if patch.ServiceType != nil {
		merged.ServiceType = *patch.ServiceType
	}
	if patch.ServiceMode != nil {
		merged.ServiceMode = *patch.ServiceMode
	}
	if patch.EstimatedDuration != nil {
		merged.EstimatedDuration = *patch.EstimatedDuration
	}
	if patch.PricingMode != nil && *patch.PricingMode == "fixed" {
		merged.MaxPrice = nil
	}

	if err := validateServiceFields(ServiceFields{
		Name:              merged.Name,
		PricingMode:       merged.PricingMode,
		MinPrice:          merged.MinPrice,
		MaxPrice:          merged.MaxPrice,
		ServiceType:       merged.ServiceType,
		ServiceMode:       merged.ServiceMode,
		EstimatedDuration: merged.EstimatedDuration,
	}); err != nil {
		return err
	}

	return s.repo.UpdateService(ctx, merged)
}

func (s *service) DeleteService(ctx context.Context, ownerID, serviceID uuid.UUID) error {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return err
	}
	return s.repo.DeleteService(ctx, serviceID, shopID)
}

func (s *service) resolveApprovedShop(ctx context.Context, ownerID uuid.UUID) (uuid.UUID, error) {
	state, err := s.repo.GetOwnerShopState(ctx, ownerID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("get shop state: %w", err)
	}
	if !state.HasShop {
		return uuid.Nil, ErrShopNotFound
	}
	if state.ShopStatus != "approved" {
		return uuid.Nil, ErrShopNotApproved
	}
	return state.ShopID, nil
}

func validateServiceFields(f ServiceFields) error {
	if f.Name == "" {
		return &ValidationError{"Name is required"}
	}
	switch f.PricingMode {
	case "fixed", "range":
	default:
		return &ValidationError{"Pricing mode must be fixed or range"}
	}
	if f.MinPrice < 0 {
		return &ValidationError{"Min price must be >= 0"}
	}
	if f.PricingMode == "fixed" && f.MaxPrice != nil {
		return &ValidationError{"Max price must not be set for fixed pricing"}
	}
	if f.PricingMode == "range" && f.MaxPrice == nil {
		return &ValidationError{"Max price is required for range pricing"}
	}
	if f.PricingMode == "range" && *f.MaxPrice <= f.MinPrice {
		return &ValidationError{"Max price must be greater than min price"}
	}
	switch f.ServiceType {
	case "standard", "diagnostic":
	default:
		return &ValidationError{"Service type must be standard or diagnostic"}
	}
	switch f.ServiceMode {
	case "in_store", "on_site":
	default:
		return &ValidationError{"Service mode must be in_store or on_site"}
	}
	if f.EstimatedDuration <= 0 {
		return &ValidationError{"Estimated duration must be > 0"}
	}
	return nil
}
