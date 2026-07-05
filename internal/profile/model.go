package profile

import (
	"time"

	"github.com/google/uuid"
)

type Profile struct {
	ID                uuid.UUID
	FullName          string
	Username          string
	Email             string
	PhoneNumber       string
	ProfileImageURL   string
	IsEmailVerified   bool
	IsProfileComplete bool
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

type UpdateProfileInput struct {
	UserID          uuid.UUID
	FullName        string
	Username        string
	PhoneNumber     string
	ProfileImageURL string
}

type ChangeEmailInput struct {
	UserID   uuid.UUID
	NewEmail string
}

type ChangePasswordInput struct {
	UserID          uuid.UUID
	Role            string
	CurrentPassword string
	NewPassword     string
}

type Address struct {
	ID          uuid.UUID
	UserID      uuid.UUID
	Label       string
	AddressLine string
	Longitude   float64
	Latitude    float64
	IsDefault   bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type CreateAddressInput struct {
	UserID      uuid.UUID
	Label       string
	AddressLine string
	Longitude   float64
	Latitude    float64
	IsDefault   bool
}

type UpdateAddressInput struct {
	ID          uuid.UUID
	UserID      uuid.UUID
	Label       string
	AddressLine string
	Longitude   float64
	Latitude    float64
	IsDefault   *bool
}
