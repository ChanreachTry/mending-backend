package auth

import (
	"time"

	"github.com/google/uuid"
)

type CreateUserWithAccountParams struct {
	FullName          string
	Username          string
	Email             string
	PhoneNumber       string
	ProfileImageURL   string
	IsEmailVerified   bool
	IsProfileComplete bool
	Provider          string
	ProviderUserID    string
	RoleName          string
}

type CompleteCustomerProfileParams struct {
	UserID          uuid.UUID
	FullName        string
	PhoneNumber     string
	ProfileImageURL string
	Address         AddressInput
}

type GetAuthAccountByProviderParams struct {
	Provider       string
	ProviderUserID string
}

type CreateSessionParams struct {
	UserID    uuid.UUID
	TokenHash string
	ExpiresAt time.Time
}

type User struct {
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

type AuthAccount struct {
	ID             uuid.UUID
	UserID         uuid.UUID
	Provider       string
	ProviderUserID string
	PasswordHash   string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type Session struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	TokenHash string
	ExpiresAt time.Time
	CreatedAt time.Time
}

func (s *Session) IsExpired() bool {
	return time.Now().After(s.ExpiresAt)
}

type SessionWithUser struct {
	Session *Session
	User    *User
}

type Role struct {
	ID   uuid.UUID
	Name string
}

type CallbackResult struct {
	AccessToken  string
	RefreshToken string
	Role         string
	User         *User
	HasShop      bool
}

type AddressInput struct {
	Label       string
	AddressLine string
	Latitude    float64
	Longitude   float64
}

type CompleteProfileInput struct {
	UserID           uuid.UUID
	FullName         string
	PhoneNumber      string
	ProfileImageURL  string
	AddressLabel     string
	AddressLine      string
	AddressLatitude  string
	AddressLongitude string
	ActiveRole       string
}

type CompleteProfileResult struct {
	AccessToken string
	User        *User
}

type TokenRefreshResult struct {
	AccessToken  string
	RefreshToken string
}
