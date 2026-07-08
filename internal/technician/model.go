package technician

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	ErrShopNotFound         = errors.New("shop not found")
	ErrShopNotApproved      = errors.New("shop is not approved")
	ErrTechnicianNotFound   = errors.New("technician not found")
	ErrUsernameTaken        = errors.New("username already taken")
	ErrEmailTaken           = errors.New("email already registered")
	ErrNoEmailOnFile        = errors.New("this technician has no email address set")
	ErrEmailAlreadyVerified = errors.New("this technician's email is already verified")
)

// TechnicianInfo is returned in list and detail responses.
type TechnicianInfo struct {
	ID              uuid.UUID       `json:"id"`
	UserID          uuid.UUID       `json:"user_id"`
	FullName        string          `json:"full_name"`
	Username        string          `json:"username"`
	Email           string          `json:"email"`
	IsEmailVerified bool            `json:"is_email_verified"`
	PhoneNumber     string          `json:"phone_number,omitempty"`
	ProfileImageURL string          `json:"profile_image_url,omitempty"`
	IsActive        bool            `json:"is_active"`
	IsBusy          bool            `json:"is_busy"`
	Schedule        []ScheduleEntry `json:"schedule,omitempty"`
	AssignedTasks   []TaskWindow    `json:"assigned_tasks,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
}

// TaskWindow is one active (non-terminal) booking assignment for a
// technician, used by the shop-owner UI to warn about scheduling conflicts
// when assigning/reassigning a technician to a different booking.
type TaskWindow struct {
	BookingID              uuid.UUID `json:"id"`
	Status                 string    `json:"status"`
	ScheduledTime          time.Time `json:"scheduled_time"`
	TotalEstimatedDuration int       `json:"total_estimated_duration"`
}

// ScheduleEntry is one weekly availability slot for a technician.
type ScheduleEntry struct {
	ID        uuid.UUID `json:"id"`
	DayOfWeek int16     `json:"day_of_week"`
	IsOff     bool      `json:"is_off"`
	StartTime string    `json:"start_time,omitempty"`
	EndTime   string    `json:"end_time,omitempty"`
}

// ScheduleInput carries one day's availability for PUT /shop/technicians/:id/schedule.
type ScheduleInput struct {
	DayOfWeek int16
	IsOff     bool
	StartTime string
	EndTime   string
}

// CreateTechnicianInput carries all fields for POST /shop/technicians.
type CreateTechnicianInput struct {
	ShopID          uuid.UUID
	FullName        string
	Username        string
	Email           string
	Password        string
	PhoneNumber     string
	ProfileImageURL string
	Schedule        []ScheduleInput
}

// PatchTechnicianInput carries optional fields for PATCH /shop/technicians/:id.
type PatchTechnicianInput struct {
	FullName        *string
	Username        *string
	Email           *string
	PhoneNumber     *string
	ProfileImageURL *string
	Password        *string
	Schedule        *[]ScheduleInput
}
