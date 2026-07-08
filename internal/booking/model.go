package booking

import (
	"time"

	"github.com/google/uuid"

	"github.com/ChanreachTry/mending-backend/internal/validation"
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
type ServiceInput = validation.ServiceInput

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
	PhoneNumber   string
	CustomerNote  string
	ImageURLs     []string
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
	EstimatedDuration *int       `json:"estimated_duration,omitempty"`
	Status            string     `json:"status"`
}

// TechnicianBrief is a compact summary of the assigned technician.
type TechnicianBrief struct {
	ID              uuid.UUID `json:"id"`
	UserID          uuid.UUID `json:"user_id"`
	FullName        string    `json:"full_name"`
	Phone           string    `json:"phone,omitempty"`
	ProfileImageURL string    `json:"profile_image_url,omitempty"`
}

// BookingInfo is used in list responses.
type BookingInfo struct {
	ID                      uuid.UUID     `json:"id"`
	Code                    string        `json:"code"`
	ShopID                  uuid.UUID     `json:"shop_id"`
	ShopName                string        `json:"shop_name"`
	ShopProfileImageURL     string        `json:"shop_profile_image_url,omitempty"`
	CustomerID              uuid.UUID     `json:"customer_id"`
	CustomerName            string        `json:"customer_name"`
	CustomerProfileImageURL string        `json:"customer_profile_image_url,omitempty"`
	Type                    BookingType   `json:"type"`
	Status                  BookingStatus `json:"status"`
	ScheduledTime           time.Time     `json:"scheduled_time"`
	TotalEstimatedDuration  int           `json:"total_estimated_duration"`
	ServiceNames            []string      `json:"service_names"`
	AddressLine             string        `json:"address_line,omitempty"`
	ShopAddressLine         string        `json:"shop_address_line,omitempty"`
	EstimatedMinTotal       float64       `json:"estimated_min_total"`
	EstimatedMaxTotal       float64       `json:"estimated_max_total"`
	InvoiceTotal            *float64      `json:"invoice_total,omitempty"`
	TechnicianName          string        `json:"technician_name,omitempty"`
	TechnicianNames         []string      `json:"technician_names,omitempty"`
	ActualDurationMinutes   *int          `json:"actual_duration_minutes,omitempty"`
	PhoneNumber             string        `json:"phone_number,omitempty"`
	CreatedAt               time.Time     `json:"created_at"`
	UpdatedAt               time.Time     `json:"updated_at"`
}

// BookingDetail is returned for single-booking responses.
type BookingDetail struct {
	BookingInfo
	AddressLine         string            `json:"address_line,omitempty"`
	Latitude            float64           `json:"latitude,omitempty"`
	Longitude           float64           `json:"longitude,omitempty"`
	PhoneNumber         string            `json:"phone_number"`
	CustomerNote        string            `json:"customer_note,omitempty"`
	CancellationReason  string            `json:"cancellation_reason,omitempty"`
	RejectionReason     string            `json:"rejection_reason,omitempty"`
	Services            []ServiceDetail   `json:"services"`
	Images              []string          `json:"images"`
	AssignedTechnicians []TechnicianBrief `json:"assigned_technicians"`
	UpdatedAt           time.Time         `json:"updated_at"`
	// PendingReschedule is the single outstanding reschedule request on this
	// booking, from either party, if any (only one can be pending at a time).
	PendingReschedule *RescheduleInfo    `json:"pending_reschedule_request,omitempty"`
	StatusLogs        []BookingStatusLog `json:"status_logs"`
}

// BookingFilter applies to list endpoints.
type BookingFilter struct {
	Status   string // empty = all; group values: active, pending, incoming, ongoing
	Search   string // optional ILIKE filter on shop name and booking code
	Page     int    // 1-indexed
	PageSize int    // default 20, max 50
}

// AvailableSlot is one available time slot returned to the customer.
type AvailableSlot struct {
	Time     string `json:"time"`     // "HH:MM"
	DateTime string `json:"datetime"` // RFC3339
}

// TechnicianTaskInfo is returned in the technician task list.
type TechnicianTaskInfo struct {
	ID                      uuid.UUID     `json:"id"`
	Code                    string        `json:"code"`
	ShopName                string        `json:"shop_name"`
	ShopServiceMode         string        `json:"shop_service_mode"`
	CustomerName            string        `json:"customer_name"`
	CustomerProfileImageURL string        `json:"customer_profile_image_url,omitempty"`
	Type                    BookingType   `json:"type"`
	Status                  BookingStatus `json:"status"`
	ScheduledTime           time.Time     `json:"scheduled_time"`
	TotalEstimatedDuration  int           `json:"total_estimated_duration"`
	AddressLine             string        `json:"address_line,omitempty"`
	ShopAddressLine         string        `json:"shop_address_line,omitempty"`
	ServiceNames            []string      `json:"service_names"`
	EstimatedMinTotal       float64       `json:"estimated_min_total"`
	EstimatedMaxTotal       float64       `json:"estimated_max_total"`
	InvoiceTotal            *float64      `json:"invoice_total,omitempty"`
	ActualDurationMinutes   *int          `json:"actual_duration_minutes,omitempty"`
	UpdatedAt               time.Time     `json:"updated_at"`
	CompletedAt             *time.Time    `json:"completed_at,omitempty"`
}

// AssignedTechnicianBrief is used in the technician task detail view.
type AssignedTechnicianBrief struct {
	ID              uuid.UUID `json:"id"`
	UserID          uuid.UUID `json:"user_id"`
	FullName        string    `json:"full_name"`
	Phone           string    `json:"phone,omitempty"`
	ProfileImageURL string    `json:"profile_image_url,omitempty"`
	IsActive        bool      `json:"is_active"`
}

// BookingStatusLog is one entry from booking_status_logs.
type BookingStatusLog struct {
	ID               uuid.UUID  `json:"id"`
	Status           string     `json:"status"`
	Note             *string    `json:"note,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	TechnicianName   *string    `json:"technician_name,omitempty"`
	TechnicianUserID *uuid.UUID `json:"technician_user_id,omitempty"`
}

// TechnicianTaskDetail is returned for the single-task detail endpoint.
type TechnicianTaskDetail struct {
	ID                      uuid.UUID                 `json:"id"`
	Code                    string                    `json:"code"`
	ShopName                string                    `json:"shop_name"`
	CustomerName            string                    `json:"customer_name"`
	CustomerPhone           string                    `json:"customer_phone,omitempty"`
	CustomerProfileImageURL string                    `json:"customer_profile_image_url,omitempty"`
	CustomerNote            string                    `json:"customer_note,omitempty"`
	Type                    BookingType               `json:"type"`
	Status                  BookingStatus             `json:"status"`
	ScheduledTime           time.Time                 `json:"scheduled_time"`
	TotalEstimatedDuration  int                       `json:"total_estimated_duration"`
	AddressLine             string                    `json:"address_line,omitempty"`
	Lat                     float64                   `json:"lat"`
	Lng                     float64                   `json:"lng"`
	ShopAddressLine         string                    `json:"shop_address_line,omitempty"`
	ShopLat                 float64                   `json:"shop_lat"`
	ShopLng                 float64                   `json:"shop_lng"`
	Services                []ServiceDetail           `json:"services"`
	Images                  []string                  `json:"images"`
	AssignedTechnicians     []AssignedTechnicianBrief `json:"assigned_technicians"`
	StatusLogs              []BookingStatusLog        `json:"status_logs"`
}

// BookingReportImage is one image in a customer-facing repair report response.
type BookingReportImage struct {
	ID               uuid.UUID `json:"id"`
	BookingServiceID uuid.UUID `json:"booking_service_id"`
	ImageURL         string    `json:"image_url"`
}

// BookingRepairReport is the customer-facing repair report for a completed booking.
type BookingRepairReport struct {
	Summary *string              `json:"summary"`
	Images  []BookingReportImage `json:"images"`
}

type emailInvoiceItem struct {
	Name        string
	Quantity    int
	UnitPrice   string
	IsCancelled bool
}

type emailInvoice struct {
	Code     string
	Items    []emailInvoiceItem
	Subtotal string
	Discount string
	Total    string
}

// RescheduleInfo is a reschedule_request record.
type RescheduleInfo struct {
	ID              uuid.UUID `json:"id"`
	BookingID       uuid.UUID `json:"booking_id"`
	RequesterID     uuid.UUID `json:"requester_id"`
	RequesterName   string    `json:"requester_name"`
	ResponderID     uuid.UUID `json:"responder_id"`
	ProposedTime    time.Time `json:"proposed_time"`
	Reason          string    `json:"reason,omitempty"`
	RejectionReason string    `json:"rejection_reason,omitempty"`
	Status          string    `json:"status"`
	RequestedAt     time.Time `json:"requested_at"`
}
