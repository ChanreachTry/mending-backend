package shop

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/auth"
	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/email"
	"github.com/ChanreachTry/mending-backend/internal/notification"
	"github.com/ChanreachTry/mending-backend/internal/storage"
	"github.com/ChanreachTry/mending-backend/internal/validation"
)

type Service interface {
	RegisterShop(ctx context.Context, input RegisterShopInput) (*auth.CallbackResult, error)
	RetryRegistration(ctx context.Context, input RegisterShopInput) (*RegistrationResult, error)
	GetShopSummary(ctx context.Context, ownerID uuid.UUID) (*MyShop, error)
	GetRegistrationStatus(ctx context.Context, ownerID uuid.UUID) (*MyRegistration, error)

	GetShopProfile(ctx context.Context, ownerID uuid.UUID) (*ShopProfile, error)
	UpdateShopProfile(ctx context.Context, input UpdateShopProfileInput) error

	ListCategories(ctx context.Context) ([]Category, error)

	DiscoverShops(ctx context.Context, callerID uuid.UUID, input DiscoverShopsInput) (*DiscoverShopsResult, error)
	GetShopDetails(ctx context.Context, shopID uuid.UUID) (*ShopDetails, error)

	CreateService(ctx context.Context, ownerID uuid.UUID, input CreateServiceInput) (*ServiceItem, error)
	ListServices(ctx context.Context, ownerID uuid.UUID) ([]ServiceItem, error)
	ListServicesForTechnicianBooking(ctx context.Context, technicianUserID, bookingID uuid.UUID) ([]ServiceItem, error)
	UpdateService(ctx context.Context, ownerID, serviceID uuid.UUID, patch PatchServiceInput) error
	DeleteService(ctx context.Context, ownerID, serviceID uuid.UUID) error
}

type service struct {
	repo    Repository
	authSvc auth.Service
	hub     *notification.Hub
	mailer  *email.Mailer
	srv     *config.ServerConfig
	store   storage.Storage
	logger  *zap.Logger
}

func NewService(repo Repository, authSvc auth.Service, hub *notification.Hub, mailer *email.Mailer, srv *config.ServerConfig, store storage.Storage, logger *zap.Logger) Service {
	return &service{
		repo:    repo,
		authSvc: authSvc,
		hub:     hub,
		mailer:  mailer,
		srv:     srv,
		store:   store,
		logger:  logger,
	}
}

func (s *service) RegisterShop(ctx context.Context, input RegisterShopInput) (*auth.CallbackResult, error) {
	state, err := s.repo.GetOwnerShopState(ctx, input.UserID)
	if err != nil {
		return nil, fmt.Errorf("check existing shop: %w", err)
	}
	if state.HasShop {
		return nil, ErrShopRegistrationAlreadySubmitted
	}

	fullName, normalizedPhone, err := validateOwnerFields(input.FullName, input.PhoneNumber)
	if err != nil {
		return nil, err
	}
	input.FullName = fullName
	input.PhoneNumber = normalizedPhone

	current, err := s.repo.GetUserByID(ctx, input.UserID)
	if err != nil {
		return nil, fmt.Errorf("get user: %w", err)
	}
	var oldOwnerImageURL string
	if input.ProfileImageURL == "" {
		input.ProfileImageURL = current.ProfileImageURL
	} else {
		oldOwnerImageURL = current.ProfileImageURL
	}

	categoryIDs, err := validateShopFields(&input)
	if err != nil {
		return nil, err
	}

	result, err := s.repo.RegisterShop(ctx, input, categoryIDs)
	if err != nil {
		return nil, fmt.Errorf("register shop: %w", err)
	}
	s.deleteStoredImage(ctx, oldOwnerImageURL)

	tokenResult, err := s.authSvc.IssueTokensForUser(ctx, input.UserID, "shop_owner")
	if err != nil {
		return nil, fmt.Errorf("issue tokens: %w", err)
	}

	s.notifyAdminsOfRegistration(result, false)

	return tokenResult, nil
}

func (s *service) RetryRegistration(ctx context.Context, input RegisterShopInput) (*RegistrationResult, error) {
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

	fullName, normalizedPhone, err := validateOwnerFields(input.FullName, input.PhoneNumber)
	if err != nil {
		return nil, err
	}
	input.FullName = fullName
	input.PhoneNumber = normalizedPhone

	current, err := s.repo.GetUserByID(ctx, input.UserID)
	if err != nil {
		return nil, fmt.Errorf("get user: %w", err)
	}
	var oldOwnerImageURL string
	if input.ProfileImageURL == "" {
		input.ProfileImageURL = current.ProfileImageURL
	} else {
		oldOwnerImageURL = current.ProfileImageURL
	}

	currentShop, err := s.repo.GetShopProfile(ctx, input.UserID)
	if err != nil {
		return nil, fmt.Errorf("get shop profile: %w", err)
	}
	var oldShopProfileImageURL, oldShopCoverImageURL string
	if input.ShopProfileImageURL == "" {
		input.ShopProfileImageURL = currentShop.ProfileImageURL
	} else {
		oldShopProfileImageURL = currentShop.ProfileImageURL
	}
	if input.CoverImageURL == "" {
		input.CoverImageURL = currentShop.CoverImageURL
	} else {
		oldShopCoverImageURL = currentShop.CoverImageURL
	}

	categoryIDs, err := validateShopFields(&input)
	if err != nil {
		return nil, err
	}

	result, err := s.repo.RetryRegistration(ctx, input, categoryIDs)
	if err != nil {
		return nil, fmt.Errorf("retry registration: %w", err)
	}
	s.deleteStoredImage(ctx, oldOwnerImageURL)
	s.deleteStoredImage(ctx, oldShopProfileImageURL)
	s.deleteStoredImage(ctx, oldShopCoverImageURL)

	s.notifyAdminsOfRegistration(result, true)

	return &result, nil
}

func (s *service) ListCategories(ctx context.Context) ([]Category, error) {
	return s.repo.ListCategories(ctx)
}

const (
	discoverDefaultLimit = 20
	// discoverMaxLimit also bounds the customer map page's "show every
	// matching shop as a marker" request (no pagination there), not just
	// the paginated dashboard list — keep it well above a typical page size.
	discoverMaxLimit = 200
)

func (s *service) DiscoverShops(ctx context.Context, callerID uuid.UUID, input DiscoverShopsInput) (*DiscoverShopsResult, error) {
	input.ExcludeOwnerID = callerID

	switch input.SortBy {
	case "":
		input.SortBy = "rating"
	case "rating", "distance":
	default:
		return nil, &validation.ValidationError{Message: "sort must be 'rating' or 'distance'"}
	}

	if (input.Lat == nil) != (input.Lng == nil) {
		return nil, &validation.ValidationError{Message: "lat and lng must be provided together"}
	}
	if input.Lat != nil && (*input.Lat < -90 || *input.Lat > 90) {
		return nil, &validation.ValidationError{Message: "lat must be between -90 and 90"}
	}
	if input.Lng != nil && (*input.Lng < -180 || *input.Lng > 180) {
		return nil, &validation.ValidationError{Message: "lng must be between -180 and 180"}
	}
	if input.Lat == nil {
		// Distance sort/radius are meaningless without an origin point.
		input.SortBy = "rating"
		input.MaxDistanceKm = nil
	}

	if input.MinRating != nil && (*input.MinRating < 0 || *input.MinRating > 5) {
		return nil, &validation.ValidationError{Message: "rating must be between 0 and 5"}
	}
	if input.PriceMin != nil && *input.PriceMin < 0 {
		return nil, &validation.ValidationError{Message: "price_min must not be negative"}
	}
	if input.PriceMax != nil && *input.PriceMax < 0 {
		return nil, &validation.ValidationError{Message: "price_max must not be negative"}
	}
	if input.PriceMin != nil && input.PriceMax != nil && *input.PriceMin > *input.PriceMax {
		return nil, &validation.ValidationError{Message: "price_min must not be greater than price_max"}
	}
	if input.MaxDistanceKm != nil && *input.MaxDistanceKm <= 0 {
		return nil, &validation.ValidationError{Message: "distance must be greater than 0"}
	}

	if input.Page < 1 {
		input.Page = 1
	}
	if input.Limit <= 0 {
		input.Limit = discoverDefaultLimit
	} else if input.Limit > discoverMaxLimit {
		input.Limit = discoverMaxLimit
	}

	return s.repo.DiscoverShops(ctx, input)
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
	hasTechnician, err := s.repo.ShopHasActiveTechnician(ctx, shopID)
	if err != nil {
		return nil, fmt.Errorf("check shop technicians: %w", err)
	}
	return &ShopDetails{
		ShopProfile:         *profile,
		Services:            services,
		HasActiveTechnician: hasTechnician,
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

func (s *service) UpdateShopProfile(ctx context.Context, input UpdateShopProfileInput) error {
	state, err := s.repo.GetOwnerShopState(ctx, input.UserID)
	if err != nil {
		return fmt.Errorf("check existing shop: %w", err)
	}
	if !state.HasShop {
		return ErrShopNotFound
	}

	var oldProfileImageURL, oldCoverImageURL string
	if input.ProfileImageURL != "" || input.CoverImageURL != "" {
		current, err := s.repo.GetShopProfile(ctx, input.UserID)
		if err != nil {
			return fmt.Errorf("get shop profile: %w", err)
		}
		if input.ProfileImageURL != "" {
			oldProfileImageURL = current.ProfileImageURL
		}
		if input.CoverImageURL != "" {
			oldCoverImageURL = current.CoverImageURL
		}
	}

	categoryIDs, err := validateOptionalShopFields(&input)
	if err != nil {
		return err
	}

	if err := s.repo.UpdateShopProfile(ctx, input, categoryIDs); err != nil {
		return err
	}
	s.deleteStoredImage(ctx, oldProfileImageURL)
	s.deleteStoredImage(ctx, oldCoverImageURL)

	return nil
}

func (s *service) CreateService(ctx context.Context, ownerID uuid.UUID, input CreateServiceInput) (*ServiceItem, error) {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	input.ShopID = shopID
	fields := ServiceFields{
		Name:              input.Name,
		Description:       input.Description,
		PricingMode:       input.PricingMode,
		MinPrice:          input.MinPrice,
		MaxPrice:          input.MaxPrice,
		ServiceType:       input.ServiceType,
		ServiceMode:       input.ServiceMode,
		EstimatedDuration: input.EstimatedDuration,
	}
	if err := validateServiceFields(&fields); err != nil {
		return nil, err
	}
	input.Name = fields.Name
	input.Description = fields.Description
	input.PricingMode = fields.PricingMode
	input.ServiceType = fields.ServiceType
	input.ServiceMode = fields.ServiceMode
	input.EstimatedDuration = fields.EstimatedDuration

	constraints, err := s.repo.GetShopServiceConstraints(ctx, shopID)
	if err != nil {
		return nil, fmt.Errorf("get shop service constraints: %w", err)
	}
	if err := validateServiceAgainstShop(constraints, input.CategoryID, input.ServiceMode); err != nil {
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

func (s *service) ListServicesForTechnicianBooking(ctx context.Context, technicianUserID, bookingID uuid.UUID) ([]ServiceItem, error) {
	items, err := s.repo.ListServicesForTechnicianBooking(ctx, technicianUserID, bookingID)
	if err != nil {
		return nil, err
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

	fields := ServiceFields{
		Name:              merged.Name,
		Description:       merged.Description,
		PricingMode:       merged.PricingMode,
		MinPrice:          merged.MinPrice,
		MaxPrice:          merged.MaxPrice,
		ServiceType:       merged.ServiceType,
		ServiceMode:       merged.ServiceMode,
		EstimatedDuration: merged.EstimatedDuration,
	}
	if err := validateServiceFields(&fields); err != nil {
		return err
	}
	merged.Name = fields.Name
	merged.Description = fields.Description
	merged.PricingMode = fields.PricingMode
	merged.ServiceType = fields.ServiceType
	merged.ServiceMode = fields.ServiceMode
	merged.EstimatedDuration = fields.EstimatedDuration

	constraints, err := s.repo.GetShopServiceConstraints(ctx, shopID)
	if err != nil {
		return fmt.Errorf("get shop service constraints: %w", err)
	}
	if err := validateServiceAgainstShop(constraints, merged.CategoryID, merged.ServiceMode); err != nil {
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

func validateServiceFields(f *ServiceFields) error {
	name, err := validation.ValidateServiceName(f.Name)
	if err != nil {
		return err
	}
	f.Name = name

	description, err := validation.ValidateServiceDescription(f.Description)
	if err != nil {
		return err
	}
	f.Description = description

	pricingMode, err := validation.ValidatePricing(f.PricingMode, f.MinPrice, f.MaxPrice)
	if err != nil {
		return err
	}
	f.PricingMode = pricingMode

	serviceType, err := validation.ValidateServiceType(f.ServiceType)
	if err != nil {
		return err
	}
	f.ServiceType = serviceType

	serviceMode, err := validation.ValidateServiceMode(f.ServiceMode, false)
	if err != nil {
		return err
	}
	f.ServiceMode = serviceMode

	duration, err := validation.ValidateEstimatedDuration(f.EstimatedDuration)
	if err != nil {
		return err
	}
	f.EstimatedDuration = duration

	return nil
}

func validateServiceAgainstShop(constraints ServiceConstraints, categoryID uuid.UUID, serviceMode string) error {
	if !slices.Contains(constraints.CategoryIDs, categoryID) {
		return &validation.ValidationError{Message: "category must be one of the shop's selected categories"}
	}

	if constraints.ServiceMode != "both" && serviceMode != constraints.ServiceMode {
		return &validation.ValidationError{Message: fmt.Sprintf("service mode must match the shop's service mode (%s)", constraints.ServiceMode)}
	}

	return nil
}

func validateOwnerFields(fullName, phoneNumber string) (string, string, error) {
	fullName, err := validation.ValidateFullName(fullName)
	if err != nil {
		return "", "", err
	}
	normalizedPhone, err := validation.ValidatePhoneNumber(phoneNumber)
	if err != nil {
		return "", "", err
	}
	return fullName, normalizedPhone, nil
}

func validateOptionalShopFields(input *UpdateShopProfileInput) ([]uuid.UUID, error) {
	if input.ServiceMode != "" {
		mode, err := validation.ValidateServiceMode(input.ServiceMode, true)
		if err != nil {
			return nil, err
		}
		input.ServiceMode = mode
	}
	if input.Name != "" {
		name, err := validation.ValidateShopName(input.Name)
		if err != nil {
			return nil, err
		}
		input.Name = name
	}
	if input.Description != "" {
		description, err := validation.ValidateShopDescription(input.Description)
		if err != nil {
			return nil, err
		}
		input.Description = description
	}
	if input.AddressLine != "" {
		addressLine, err := validation.ValidateAddressLine(input.AddressLine)
		if err != nil {
			return nil, err
		}
		if err := validation.ValidateCambodiaCoordinates(input.Latitude, input.Longitude); err != nil {
			return nil, err
		}
		input.AddressLine = addressLine
	}
	if input.ProfileImageURL != "" {
		profileImageURL, err := validation.ValidateImageURL(input.ProfileImageURL)
		if err != nil {
			return nil, err
		}
		input.ProfileImageURL = profileImageURL
	}
	if input.CoverImageURL != "" {
		coverImageURL, err := validation.ValidateImageURL(input.CoverImageURL)
		if err != nil {
			return nil, err
		}
		input.CoverImageURL = coverImageURL
	}
	var categoryIDs []uuid.UUID
	if input.CategoryIDs != nil {
		ids, err := validation.ValidateCategoryIDs(*input.CategoryIDs)
		if err != nil {
			return nil, err
		}
		categoryIDs = ids
	}
	if input.Contacts != nil {
		if err := validation.ValidateContacts(*input.Contacts); err != nil {
			return nil, err
		}
	}
	if input.OperatingHours != nil {
		if err := validation.ValidateOperatingHours(*input.OperatingHours); err != nil {
			return nil, err
		}
	}

	return categoryIDs, nil
}

func validateShopFields(input *RegisterShopInput) ([]uuid.UUID, error) {
	name, err := validation.ValidateShopName(input.ShopName)
	if err != nil {
		return nil, err
	}
	input.ShopName = name

	description, err := validation.ValidateShopDescription(input.Description)
	if err != nil {
		return nil, err
	}
	input.Description = description

	mode, err := validation.ValidateServiceMode(input.ServiceMode, true)
	if err != nil {
		return nil, err
	}
	input.ServiceMode = mode

	addressLine, err := validation.ValidateAddressLine(input.AddressLine)
	if err != nil {
		return nil, err
	}
	input.AddressLine = addressLine

	if err := validation.ValidateFloatCoordinates(input.Latitude, input.Longitude); err != nil {
		return nil, err
	}

	shopProfileImageURL, err := validation.ValidateImageURL(input.ShopProfileImageURL)
	if err != nil {
		return nil, err
	}
	input.ShopProfileImageURL = shopProfileImageURL

	shopCoverImageURL, err := validation.ValidateImageURL(input.CoverImageURL)
	if err != nil {
		return nil, err
	}
	input.CoverImageURL = shopCoverImageURL

	if err := validation.ValidateContacts(input.Contacts); err != nil {
		return nil, err
	}

	if err := validation.ValidateOperatingHours(input.OperatingHours); err != nil {
		return nil, err
	}

	categoryIDs, err := validation.ValidateCategoryIDs(input.CategoryIDs)
	if err != nil {
		return nil, err
	}

	return categoryIDs, nil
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

func (s *service) notifyAdminsOfRegistration(result RegistrationResult, resubmission bool) {
	verb := "submitted"
	if resubmission {
		verb = "re-submitted"
	}

	event := notification.Event{
		ID:       result.RegistrationID.String(),
		Role:     "admin",
		Type:     "shop_registration",
		Title:    "New Shop Registration",
		Body:     fmt.Sprintf("'%s' has %s a registration request.", result.ShopName, verb),
		Metadata: []byte(fmt.Sprintf(`{"shop_id":%q,"registration_id":%q}`, result.ShopID, result.RegistrationID)),
	}
	for _, admin := range result.AdminUsers {
		s.hub.Publish(admin.ID, event)
	}

	go s.sendAdminEmails(result.AdminUsers, result.ShopName, result.RegistrationID.String(), resubmission)
}

func (s *service) sendAdminEmails(admins []AdminUser, shopName, registrationID string, resubmission bool) {
	to := make([]string, 0, len(admins))
	for _, a := range admins {
		if a.Email != "" {
			to = append(to, a.Email)
		}
	}
	if len(to) == 0 {
		return
	}

	verb := "submitted"
	subject := "New Shop Registration: " + shopName
	if resubmission {
		verb = "re-submitted"
		subject = "Shop Registration Re-submitted: " + shopName
	}

	adminBase := s.srv.AdminURL
	if adminBase == "" {
		adminBase = s.srv.FrontendURL
	}
	reviewURL := fmt.Sprintf("%s/admin/requests/%s", adminBase, registrationID)

	body := template.HTML(fmt.Sprintf(`
<p>Hi there,</p>
<p><strong>%s</strong> just %s a shop registration and is waiting on your review before they can start taking bookings.</p>`,
		shopName, verb))

	infoNote := template.HTML(fmt.Sprintf(
		`Registration ID: <strong>%s</strong>. The sooner this gets reviewed, the sooner a new shop owner can get started on Mending.`,
		registrationID))

	html, err := email.Render(email.TemplateData{
		Title:        "New Shop Registration",
		Subtitle:     shopName + " is waiting for review",
		Body:         body,
		InfoNote:     infoNote,
		CTALabel:     "Review Registration",
		CTAURL:       reviewURL,
		AssetBaseURL: s.srv.FrontendURL,
	})
	if err != nil {
		s.logger.Error("failed to render admin notification email", zap.Error(err))
		return
	}

	if err := s.mailer.SendThreaded(to, subject, html, "registration-"+registrationID); err != nil {
		s.logger.Error("failed to send admin notification email", zap.Error(err))
	}
}

func (s *service) deleteStoredImage(ctx context.Context, url string) {
	if url == "" {
		return
	}
	if err := s.store.DeleteByURL(ctx, url); err != nil {
		s.logger.Warn("failed to delete replaced image from storage", zap.String("url", url), zap.Error(err))
	}
}
