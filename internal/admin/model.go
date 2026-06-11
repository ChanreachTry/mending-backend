package admin

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	ErrRegistrationNotFound   = errors.New("registration not found")
	ErrRegistrationNotPending = errors.New("registration is not pending")
)

// RegistrationListItem is one row in the admin list view.
type RegistrationListItem struct {
	RegistrationID uuid.UUID  `json:"registration_id"`
	Status         string     `json:"status"`
	SubmittedAt    time.Time  `json:"submitted_at"`
	ReviewedAt     *time.Time `json:"reviewed_at,omitempty"`
	ShopID         uuid.UUID  `json:"shop_id"`
	ShopName       string     `json:"shop_name"`
	OwnerID        uuid.UUID  `json:"owner_id"`
	OwnerFullName  string     `json:"owner_full_name"`
	OwnerEmail     string     `json:"owner_email,omitempty"`
}

// RegistrationDetail is the full admin view of a single registration.
type RegistrationDetail struct {
	RegistrationID  uuid.UUID  `json:"registration_id"`
	Status          string     `json:"status"`
	RejectionReason string     `json:"rejection_reason,omitempty"`
	SubmittedAt     time.Time  `json:"submitted_at"`
	ReviewedAt      *time.Time `json:"reviewed_at,omitempty"`
	Shop            ShopInfo   `json:"shop"`
	Owner           OwnerInfo  `json:"owner"`
}

type ShopInfo struct {
	ID              uuid.UUID          `json:"id"`
	Name            string             `json:"name"`
	Status          string             `json:"status"`
	Description     string             `json:"description,omitempty"`
	AddressLine     string             `json:"address_line"`
	Latitude        float64            `json:"latitude"`
	Longitude       float64            `json:"longitude"`
	ServiceMode     string             `json:"service_mode"`
	ProfileImageURL string             `json:"profile_image_url,omitempty"`
	CoverImageURL   string             `json:"cover_image_url,omitempty"`
	CreatedAt       time.Time          `json:"created_at"`
	Contacts        []ContactEntry     `json:"contacts"`
	OperatingHours  []OperatingHourEntry `json:"operating_hours"`
	Categories      []CategoryEntry    `json:"categories"`
}

type ContactEntry struct {
	ID        uuid.UUID `json:"id"`
	Type      string    `json:"type"`
	Label     string    `json:"label,omitempty"`
	Value     string    `json:"value"`
	SortOrder int32     `json:"sort_order"`
}

type OperatingHourEntry struct {
	ID        uuid.UUID `json:"id"`
	DayOfWeek int16     `json:"day_of_week"`
	IsClosed  bool      `json:"is_closed"`
	OpenTime  string    `json:"open_time,omitempty"`
	CloseTime string    `json:"close_time,omitempty"`
}

type CategoryEntry struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type OwnerInfo struct {
	ID          uuid.UUID `json:"id"`
	FullName    string    `json:"full_name"`
	Email       string    `json:"email,omitempty"`
	PhoneNumber string    `json:"phone_number,omitempty"`
}

// ReviewInput carries the data needed to approve or reject a registration.
type ReviewInput struct {
	RegistrationID uuid.UUID
	ReviewerID     uuid.UUID
	Reason         string // required for rejection, optional for approval
}

// ReviewNotifyData is the data the service needs to send SSE + email after review.
type ReviewNotifyData struct {
	OwnerID        uuid.UUID
	OwnerEmail     string
	OwnerName      string
	ShopName       string
	RegistrationID uuid.UUID
}
