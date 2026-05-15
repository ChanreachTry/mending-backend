package auth

import (
	"time"

	"github.com/google/uuid"
)

type User struct {
	ID              uuid.UUID
	FirstName       string
	LastName        string
	Username        string
	Email           string
	EmailVerified   bool
	PhoneNumber     string
	ProfileImageURL string
	ProfileComplete bool
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func (u *User) FullName() string {
	return u.FirstName + " " + u.LastName
}

type AuthAccount struct {
	ID             uuid.UUID
	UserID         uuid.UUID
	Provider       string
	ProviderUserID string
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

type SessionWithUser struct {
	Session *Session
	User    *User
}

func (s *Session) IsExpired() bool {
	return time.Now().After(s.ExpiresAt)
}

type OAuthCallbackResult struct {
	User         *User
	AccessToken  string
	RefreshToken string
}

type OnboardingInput struct {
	UserID         uuid.UUID
	FirstName      string
	LastName       string
	Username       string
	PhoneNumber    string
	Picture        string
	Provider       string
	ProviderUserID string
	Email          string
	EmailVerified  bool
}

type TokenRefreshResult struct {
	AccessToken  string
	RefreshToken string
}

type Role struct {
	ID          uuid.UUID
	Name        string
	Description string
}

type PendingUser struct {
	Provider       string
	ProviderUserID string
	Email          string
	EmailVerified  bool
	FirstName      string
	LastName       string
	Picture        string
}
