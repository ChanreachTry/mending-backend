package booking

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/notification"
)

type Service interface {
	// Customer operations
	GetAvailableSlots(ctx context.Context, shopID uuid.UUID, date time.Time, durationMins int) ([]time.Time, error)
	CreateBooking(ctx context.Context, input CreateBookingInput) (*BookingDetail, error)
	ListMyBookings(ctx context.Context, customerID uuid.UUID, f BookingFilter) ([]BookingInfo, int64, error)
	GetMyBooking(ctx context.Context, customerID, bookingID uuid.UUID) (*BookingDetail, error)
	CancelMyBooking(ctx context.Context, customerID, bookingID uuid.UUID, reason string) error
	RescheduleDirectly(ctx context.Context, customerID, bookingID uuid.UUID, newTime time.Time) error
	CreateCustomerRescheduleRequest(ctx context.Context, customerID, bookingID uuid.UUID, proposedTime time.Time, reason string) (*RescheduleInfo, error)

	// Shop owner operations
	ListShopBookings(ctx context.Context, ownerID uuid.UUID, f BookingFilter) ([]BookingInfo, int64, error)
	GetShopBooking(ctx context.Context, ownerID, bookingID uuid.UUID) (*BookingDetail, error)
	ConfirmBooking(ctx context.Context, ownerID, bookingID uuid.UUID) error
	RejectBooking(ctx context.Context, ownerID, bookingID uuid.UUID, reason string) error
	CancelShopBooking(ctx context.Context, ownerID, bookingID uuid.UUID, reason string) error
	AssignTechnician(ctx context.Context, ownerID, bookingID, techID uuid.UUID) (*BookingDetail, error)
	CreateOwnerRescheduleRequest(ctx context.Context, ownerID, bookingID uuid.UUID, proposedTime time.Time, reason string) (*RescheduleInfo, error)

	// Shared
	RespondRescheduleRequest(ctx context.Context, responderID, requestID uuid.UUID, approve bool, rejectionReason string) error
}

type service struct {
	repo   Repository
	hub    *notification.Hub
	logger *zap.Logger
}

func NewService(repo Repository, hub *notification.Hub, logger *zap.Logger) Service {
	return &service{repo: repo, hub: hub, logger: logger}
}

// resolveApprovedShop returns the shopID for an owner, erroring if not found or not approved.
func (s *service) resolveApprovedShop(ctx context.Context, ownerID uuid.UUID) (uuid.UUID, error) {
	shopID, status, hasShop, err := s.repo.GetOwnerShopID(ctx, ownerID)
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

func (s *service) notify(userID uuid.UUID, event notification.Event) {
	go s.hub.Publish(userID, event)
}

// ---- Customer operations ----

func (s *service) GetAvailableSlots(ctx context.Context, shopID uuid.UUID, date time.Time, durationMins int) ([]time.Time, error) {
	return s.repo.GetAvailableSlots(ctx, shopID, date, durationMins)
}

func (s *service) CreateBooking(ctx context.Context, input CreateBookingInput) (*BookingDetail, error) {
	if len(input.Services) == 0 {
		return nil, ErrNoServicesProvided
	}
	if input.Type == TypeOnSite && (input.AddressLine == "" || (input.Latitude == 0 && input.Longitude == 0)) {
		return nil, ErrOnSiteRequiresAddress
	}

	// Collect unique service IDs for DB fetch.
	svcIDSet := make(map[uuid.UUID]bool)
	for _, si := range input.Services {
		if si.Quantity < 1 {
			si.Quantity = 1
		}
		svcIDSet[si.ServiceID] = true
	}
	svcIDs := make([]uuid.UUID, 0, len(svcIDSet))
	for id := range svcIDSet {
		svcIDs = append(svcIDs, id)
	}

	services, err := s.repo.GetServicesForShop(ctx, input.ShopID, svcIDs)
	if err != nil {
		return nil, fmt.Errorf("fetch services: %w", err)
	}
	if len(services) != len(svcIDs) {
		return nil, ErrServiceNotFound
	}

	detail, ownerUserID, err := s.repo.CreateBooking(ctx, input, services)
	if err != nil {
		return nil, err
	}

	s.notify(ownerUserID, notification.Event{
		ID:    detail.ID.String(),
		Type:  "booking_created",
		Title: "New Booking Request",
		Body:  fmt.Sprintf("A new booking (%s) has been requested.", detail.Code),
		Metadata: []byte(fmt.Sprintf(`{"booking_id":%q,"booking_code":%q}`,
			detail.ID, detail.Code)),
	})
	return detail, nil
}

func (s *service) ListMyBookings(ctx context.Context, customerID uuid.UUID, f BookingFilter) ([]BookingInfo, int64, error) {
	return s.repo.ListCustomerBookings(ctx, customerID, f)
}

func (s *service) GetMyBooking(ctx context.Context, customerID, bookingID uuid.UUID) (*BookingDetail, error) {
	return s.repo.GetBookingAsCustomer(ctx, bookingID, customerID)
}

func (s *service) CancelMyBooking(ctx context.Context, customerID, bookingID uuid.UUID, reason string) error {
	ownerUserID, err := s.repo.CancelBookingAsCustomer(ctx, bookingID, customerID, reason)
	if err != nil {
		return err
	}
	s.notify(ownerUserID, notification.Event{
		ID:    bookingID.String(),
		Type:  "booking_cancelled",
		Title: "Booking Cancelled",
		Body:  "A customer has cancelled their booking.",
		Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID)),
	})
	return nil
}

func (s *service) RescheduleDirectly(ctx context.Context, customerID, bookingID uuid.UUID, newTime time.Time) error {
	return s.repo.RescheduleDirectly(ctx, bookingID, customerID, newTime)
}

func (s *service) CreateCustomerRescheduleRequest(ctx context.Context, customerID, bookingID uuid.UUID, proposedTime time.Time, reason string) (*RescheduleInfo, error) {
	// Responder is the shop owner — fetch their user ID via the booking's shop.
	detail, err := s.repo.GetBookingAsCustomer(ctx, bookingID, customerID)
	if err != nil {
		return nil, err
	}

	ownerUserID, fetchErr := s.getShopOwnerUserID(ctx, detail.ShopID)
	if fetchErr != nil {
		return nil, fetchErr
	}

	info, err := s.repo.CreateRescheduleRequest(ctx, bookingID, customerID, ownerUserID, proposedTime, reason)
	if err != nil {
		return nil, err
	}
	s.notify(ownerUserID, notification.Event{
		ID:    info.ID.String(),
		Type:  "reschedule_requested",
		Title: "Reschedule Request",
		Body:  fmt.Sprintf("A customer has requested to reschedule booking %s.", detail.Code),
		Metadata: []byte(fmt.Sprintf(`{"reschedule_id":%q,"booking_id":%q}`,
			info.ID, bookingID)),
	})
	return info, nil
}

// ---- Shop owner operations ----

func (s *service) ListShopBookings(ctx context.Context, ownerID uuid.UUID, f BookingFilter) ([]BookingInfo, int64, error) {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return nil, 0, err
	}
	return s.repo.ListShopBookings(ctx, shopID, f)
}

func (s *service) GetShopBooking(ctx context.Context, ownerID, bookingID uuid.UUID) (*BookingDetail, error) {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	return s.repo.GetBookingAsOwner(ctx, bookingID, shopID)
}

func (s *service) ConfirmBooking(ctx context.Context, ownerID, bookingID uuid.UUID) error {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return err
	}
	customerID, err := s.repo.ConfirmBooking(ctx, bookingID, shopID)
	if err != nil {
		return err
	}
	s.notify(customerID, notification.Event{
		ID:    bookingID.String(),
		Type:  "booking_confirmed",
		Title: "Booking Confirmed",
		Body:  "Your booking has been confirmed by the shop.",
		Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID)),
	})
	return nil
}

func (s *service) RejectBooking(ctx context.Context, ownerID, bookingID uuid.UUID, reason string) error {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return err
	}
	customerID, err := s.repo.RejectBooking(ctx, bookingID, shopID, reason)
	if err != nil {
		return err
	}
	s.notify(customerID, notification.Event{
		ID:    bookingID.String(),
		Type:  "booking_rejected",
		Title: "Booking Not Accepted",
		Body:  fmt.Sprintf("Your booking was not accepted. Reason: %s", reason),
		Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID)),
	})
	return nil
}

func (s *service) CancelShopBooking(ctx context.Context, ownerID, bookingID uuid.UUID, reason string) error {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return err
	}
	customerID, err := s.repo.CancelBookingAsOwner(ctx, bookingID, shopID, reason)
	if err != nil {
		return err
	}
	s.notify(customerID, notification.Event{
		ID:    bookingID.String(),
		Type:  "booking_cancelled",
		Title: "Booking Cancelled",
		Body:  fmt.Sprintf("Your booking has been cancelled by the shop. Reason: %s", reason),
		Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID)),
	})
	return nil
}

func (s *service) AssignTechnician(ctx context.Context, ownerID, bookingID, techID uuid.UUID) (*BookingDetail, error) {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	return s.repo.AssignTechnician(ctx, bookingID, shopID, techID)
}

func (s *service) CreateOwnerRescheduleRequest(ctx context.Context, ownerID, bookingID uuid.UUID, proposedTime time.Time, reason string) (*RescheduleInfo, error) {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	detail, err := s.repo.GetBookingAsOwner(ctx, bookingID, shopID)
	if err != nil {
		return nil, err
	}
	// Responder is the customer.
	info, err := s.repo.CreateRescheduleRequest(ctx, bookingID, ownerID, detail.CustomerID, proposedTime, reason)
	if err != nil {
		return nil, err
	}
	s.notify(detail.CustomerID, notification.Event{
		ID:    info.ID.String(),
		Type:  "reschedule_requested",
		Title: "Reschedule Request",
		Body:  fmt.Sprintf("The shop has requested to reschedule your booking %s.", detail.Code),
		Metadata: []byte(fmt.Sprintf(`{"reschedule_id":%q,"booking_id":%q}`,
			info.ID, bookingID)),
	})
	return info, nil
}

// ---- Shared ----

func (s *service) RespondRescheduleRequest(ctx context.Context, responderID, requestID uuid.UUID, approve bool, rejectionReason string) error {
	bookingID, requesterID, proposedTime, _, err := s.repo.GetRescheduleRequestForRespond(ctx, requestID, responderID)
	if err != nil {
		return err
	}

	if approve {
		reqID, err := s.repo.ApproveRescheduleRequest(ctx, requestID, responderID, bookingID, proposedTime)
		if err != nil {
			return err
		}
		s.notify(reqID, notification.Event{
			ID:    requestID.String(),
			Type:  "reschedule_approved",
			Title: "Reschedule Approved",
			Body:  fmt.Sprintf("Your reschedule request has been approved. New time: %s", proposedTime.Format(time.RFC3339)),
			Metadata: []byte(fmt.Sprintf(`{"reschedule_id":%q,"booking_id":%q}`,
				requestID, bookingID)),
		})
	} else {
		_, err := s.repo.RejectRescheduleRequest(ctx, requestID, responderID, rejectionReason)
		if err != nil {
			return err
		}
		s.notify(requesterID, notification.Event{
			ID:    requestID.String(),
			Type:  "reschedule_rejected",
			Title: "Reschedule Not Accepted",
			Body:  "Your reschedule request was not accepted.",
			Metadata: []byte(fmt.Sprintf(`{"reschedule_id":%q,"booking_id":%q}`,
				requestID, bookingID)),
		})
	}
	return nil
}

// getShopOwnerUserID fetches the owner's user ID for a given shop ID.
func (s *service) getShopOwnerUserID(ctx context.Context, shopID uuid.UUID) (uuid.UUID, error) {
	return s.repo.GetShopOwnerUserID(ctx, shopID)
}
