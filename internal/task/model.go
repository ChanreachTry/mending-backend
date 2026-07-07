package task

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	ErrTaskNotFound          = errors.New("task not found or not assigned to you")
	ErrInvalidTransition     = errors.New("invalid status transition")
	ErrReportNotFound        = errors.New("repair report not found")
	ErrImageLimitReached   = errors.New("maximum completion images already uploaded for this service")
	ErrTechnicianNotActive = errors.New("your technician account is not active")
	ErrServiceNotInBooking   = errors.New("service does not belong to this booking")
)

// maxCompletionImagesPerServiceUnit caps completion images per *quantity
// unit* of a booking service, not per service row — e.g. a service booked
// with quantity 3 allows up to 6 images total (one image group per unit, up
// to this many each), matching the technician UI which uploads per unit.
const maxCompletionImagesPerServiceUnit = 2

// onSiteTransitions defines the status progression for on-site bookings.
var onSiteTransitions = map[string]string{
	"assigned":   "on_the_way",
	"on_the_way": "arrived",
	"arrived":    "checking",
	"checking":   "repairing",
	"repairing":  "completed",
}

// inStoreTransitions defines the status progression for in-store bookings.
var inStoreTransitions = map[string]string{
	"assigned":  "arrived",
	"arrived":   "checking",
	"checking":  "repairing",
	"repairing": "completed",
}

// TaskFilter is applied to list endpoints.
type TaskFilter struct {
	Status   string
	Page     int
	PageSize int
}

// StatusLog is one entry from booking_status_logs.
type StatusLog struct {
	ID             uuid.UUID `json:"id"`
	Status         string    `json:"status"`
	Note           *string   `json:"note,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	TechnicianName *string   `json:"technician_name,omitempty"`
}

// ServiceItem is one service line within a task.
type ServiceItem struct {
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

// ReportImage is one completion image in a repair report.
type ReportImage struct {
	ID               uuid.UUID `json:"id"`
	BookingServiceID uuid.UUID `json:"booking_service_id"`
	ServiceName      string    `json:"service_name"`
	ImageURL         string    `json:"image_url"`
	UploadedAt       time.Time `json:"uploaded_at"`
}

// RepairReport is the repair_reports row with its images.
type RepairReport struct {
	ID        uuid.UUID     `json:"id"`
	BookingID uuid.UUID     `json:"booking_id"`
	Summary   *string       `json:"summary"` // null until technician writes it
	Images    []ReportImage `json:"images"`
	CreatedAt time.Time     `json:"created_at"`
	UpdatedAt time.Time     `json:"updated_at"`
}

// TaskSummary is used in list responses.
type TaskSummary struct {
	ID                     uuid.UUID `json:"id"`
	Code                   string    `json:"code"`
	ShopName               string    `json:"shop_name"`
	Type                   string    `json:"type"`
	Status                 string    `json:"status"`
	ScheduledTime          time.Time `json:"scheduled_time"`
	TotalEstimatedDuration int       `json:"total_estimated_duration"`
	AddressLine            string    `json:"address_line,omitempty"`
	CustomerName           string    `json:"customer_name"`
	AssignedAt             time.Time `json:"assigned_at"`
	CreatedAt              time.Time `json:"created_at"`
}

// TaskDetail is returned for single-task responses.
type TaskDetail struct {
	TaskSummary
	Services     []ServiceItem `json:"services"`
	StatusLogs   []StatusLog   `json:"status_logs"`
	RepairReport *RepairReport `json:"repair_report,omitempty"`
}

// UpdateStatusInput is the request body for PATCH /tasks/:id/status.
type UpdateStatusInput struct {
	Status string `json:"status" binding:"required"`
	Note   string `json:"note"`
}

// AddNoteInput is the request body for POST /tasks/:id/notes.
type AddNoteInput struct {
	Note string `json:"note" binding:"required"`
}
