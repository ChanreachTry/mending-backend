package booking

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	ErrShopNotFound               = errors.New("shop not found")
	ErrShopNotApproved            = errors.New("shop is not approved")
	ErrBookingNotFound            = errors.New("booking not found")
	ErrTechnicianNotFound         = errors.New("technician not found")
	ErrSlotUnavailable            = errors.New("selected time slot is not available")
	ErrInvalidBookingStatus       = errors.New("this action is not allowed in the current booking status")
	ErrForbidden                  = errors.New("not authorized to perform this action")
	ErrShopClosed                 = errors.New("shop is closed on the requested date")
	ErrNoServicesProvided         = errors.New("at least one service is required")
	ErrServiceNotFound            = errors.New("one or more services not found in this shop")
	ErrOnSiteRequiresAddress      = errors.New("on-site bookings require an address and location")
	ErrPendingRescheduleExists    = errors.New("a reschedule request is already pending for this booking")
	ErrRescheduleNotAllowed       = errors.New("rescheduling is not allowed in the current booking status")
	ErrRescheduleRequestNotFound  = errors.New("reschedule request not found")
	ErrNotRescheduleResponder     = errors.New("you are not authorized to respond to this reschedule request")
	ErrRescheduleAlreadyResponded = errors.New("this reschedule request has already been responded to")
)

type BookingStatus string

const (
	StatusPending   BookingStatus = "pending"
	StatusConfirmed BookingStatus = "confirmed"
	StatusRejected  BookingStatus = "rejected"
	StatusCancelled BookingStatus = "cancelled"
	StatusAssigned  BookingStatus = "assigned"
	StatusOnTheWay  BookingStatus = "on_the_way"
	StatusArrived   BookingStatus = "arrived"
	StatusChecking  BookingStatus = "checking"
	StatusRepairing BookingStatus = "repairing"
	StatusCompleted BookingStatus = "completed"
)

type BookingType string

const (
	TypeInStore BookingType = "in_store"
	TypeOnSite  BookingType = "on_site"
)

// ServiceInput is one service line from the customer's booking request.
type ServiceInput struct {
	ServiceID    uuid.UUID `json:"service_id"`
	Quantity     int       `json:"quantity"`
	CustomerNote string    `json:"customer_note"`
}

// CreateBookingInput carries all fields for POST /bookings.
type CreateBookingInput struct {
	CustomerID    uuid.UUID
	ShopID        uuid.UUID
	Type          BookingType
	ScheduledTime time.Time
	Services      []ServiceInput
	AddressLine   string
	Latitude      float64
	Longitude     float64
}

// ServiceDetail is one service line in a booking response.
type ServiceDetail struct {
	ID                uuid.UUID  `json:"id"`
	ServiceID         *uuid.UUID `json:"service_id,omitempty"`
	ServiceName       string     `json:"service_name"`
	PricingMode       string     `json:"pricing_mode"`
	MinPrice          string     `json:"min_price"`
	MaxPrice          *string    `json:"max_price,omitempty"`
	ServiceType       string     `json:"service_type"`
	Quantity          int        `json:"quantity"`
	EstimatedDuration int        `json:"estimated_duration"`
	CustomerNote      string     `json:"customer_note,omitempty"`
	Status            string     `json:"status"`
}

// TechnicianBrief is a compact summary of the assigned technician.
type TechnicianBrief struct {
	ID       uuid.UUID `json:"id"`
	FullName string    `json:"full_name"`
	Phone    string    `json:"phone,omitempty"`
}

// BookingInfo is used in list responses.
type BookingInfo struct {
	ID                     uuid.UUID     `json:"id"`
	Code                   string        `json:"code"`
	ShopID                 uuid.UUID     `json:"shop_id"`
	ShopName               string        `json:"shop_name"`
	CustomerID             uuid.UUID     `json:"customer_id"`
	CustomerName           string        `json:"customer_name"`
	Type                   BookingType   `json:"type"`
	Status                 BookingStatus `json:"status"`
	ScheduledTime          time.Time     `json:"scheduled_time"`
	TotalEstimatedDuration int           `json:"total_estimated_duration"`
	CreatedAt              time.Time     `json:"created_at"`
}

// BookingDetail is returned for single-booking responses.
type BookingDetail struct {
	BookingInfo
	AddressLine        string           `json:"address_line,omitempty"`
	CancellationReason string           `json:"cancellation_reason,omitempty"`
	Services           []ServiceDetail  `json:"services"`
	AssignedTechnician *TechnicianBrief `json:"assigned_technician,omitempty"`
	UpdatedAt          time.Time        `json:"updated_at"`
}

// BookingFilter applies to list endpoints.
type BookingFilter struct {
	Status   string // empty = all
	Page     int    // 1-indexed
	PageSize int    // default 20, max 50
}

// AvailableSlot is one available time slot returned to the customer.
type AvailableSlot struct {
	Time     string `json:"time"`     // "HH:MM"
	DateTime string `json:"datetime"` // RFC3339
}

// RescheduleInfo is a reschedule_request record.
type RescheduleInfo struct {
	ID            uuid.UUID `json:"id"`
	BookingID     uuid.UUID `json:"booking_id"`
	RequesterID   uuid.UUID `json:"requester_id"`
	RequesterName string    `json:"requester_name"`
	ResponderID   uuid.UUID `json:"responder_id"`
	ProposedTime  time.Time `json:"proposed_time"`
	Reason        string    `json:"reason,omitempty"`
	Status        string    `json:"status"`
	RequestedAt   time.Time `json:"requested_at"`
}
