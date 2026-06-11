package shop

import (
	"time"

	"github.com/google/uuid"
)

type ContactInput struct {
	Type      string `json:"type"`
	Label     string `json:"label"`
	Value     string `json:"value"`
	SortOrder int32  `json:"sort_order"`
}

type OperatingHourInput struct {
	DayOfWeek int16  `json:"day_of_week"`
	IsClosed  bool   `json:"is_closed"`
	OpenTime  string `json:"open_time"`
	CloseTime string `json:"close_time"`
}

type RegisterShopInput struct {
	UserID              uuid.UUID
	FullName            string
	PhoneNumber         string
	ProfileImageURL     string
	ShopName            string
	Description         string
	ShopProfileImageURL string
	CoverImageURL       string
	AddressLine         string
	Latitude            float64
	Longitude           float64
	ServiceMode         string
	CategoryIDs         []uuid.UUID
	Contacts            []ContactInput
	OperatingHours      []OperatingHourInput
}

type RegistrationResult struct {
	ShopID         uuid.UUID
	RegistrationID uuid.UUID
	ShopName       string
	AdminUsers     []AdminUser
}

type AdminUser struct {
	ID    uuid.UUID
	Email string
}

type Category struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type OwnerShopState struct {
	HasShop    bool
	ShopID     uuid.UUID
	ShopStatus string
}

type MyShop struct {
	ID                 uuid.UUID `json:"id"`
	Name               string    `json:"name"`
	Status             string    `json:"status"`
	RegistrationID     uuid.UUID `json:"registration_id"`
	RegistrationStatus string    `json:"registration_status"`
}

type MyRegistration struct {
	ShopID             uuid.UUID  `json:"shop_id"`
	ShopName           string     `json:"shop_name"`
	ShopStatus         string     `json:"shop_status"`
	Description        string     `json:"description,omitempty"`
	AddressLine        string     `json:"address_line"`
	ServiceMode        string     `json:"service_mode"`
	ProfileImageURL    string     `json:"profile_image_url,omitempty"`
	CoverImageURL      string     `json:"cover_image_url,omitempty"`
	RegistrationID     uuid.UUID  `json:"registration_id"`
	RegistrationStatus string     `json:"registration_status"`
	RejectionReason    string     `json:"rejection_reason,omitempty"`
	SubmittedAt        time.Time  `json:"submitted_at"`
	ReviewedAt         *time.Time `json:"reviewed_at,omitempty"`
}

type ContactInfo struct {
	ID        uuid.UUID `json:"id"`
	Type      string    `json:"type"`
	Label     string    `json:"label,omitempty"`
	Value     string    `json:"value"`
	SortOrder int32     `json:"sort_order"`
}

type OperatingHourInfo struct {
	ID        uuid.UUID `json:"id"`
	DayOfWeek int16     `json:"day_of_week"`
	IsClosed  bool      `json:"is_closed"`
	OpenTime  string    `json:"open_time,omitempty"`
	CloseTime string    `json:"close_time,omitempty"`
}

type ShopProfile struct {
	ID              uuid.UUID           `json:"id"`
	Name            string              `json:"name"`
	Status          string              `json:"status"`
	Description     string              `json:"description,omitempty"`
	AddressLine     string              `json:"address_line"`
	Latitude        float64             `json:"latitude"`
	Longitude       float64             `json:"longitude"`
	ServiceMode     string              `json:"service_mode"`
	ProfileImageURL string              `json:"profile_image_url,omitempty"`
	CoverImageURL   string              `json:"cover_image_url,omitempty"`
	AverageRating   float64             `json:"average_rating"`
	ReviewCount     int32               `json:"review_count"`
	Contacts        []ContactInfo       `json:"contacts"`
	OperatingHours  []OperatingHourInfo `json:"operating_hours"`
	Categories      []Category          `json:"categories"`
	CreatedAt       time.Time           `json:"created_at"`
	UpdatedAt       time.Time           `json:"updated_at"`
}

type ServiceItem struct {
	ID                uuid.UUID `json:"id"`
	CategoryID        uuid.UUID `json:"category_id"`
	CategoryName      string    `json:"category_name"`
	Name              string    `json:"name"`
	Description       string    `json:"description,omitempty"`
	PricingMode       string    `json:"pricing_mode"`
	MinPrice          float64   `json:"min_price"`
	MaxPrice          *float64  `json:"max_price,omitempty"`
	ServiceType       string    `json:"service_type"`
	ServiceMode       string    `json:"service_mode"`
	EstimatedDuration int32     `json:"estimated_duration"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

type ServiceFields struct {
	Name              string
	PricingMode       string
	MinPrice          float64
	MaxPrice          *float64
	ServiceType       string
	ServiceMode       string
	EstimatedDuration int32
}

type CreateServiceInput struct {
	ShopID            uuid.UUID
	CategoryID        uuid.UUID
	Name              string
	Description       string
	PricingMode       string
	MinPrice          float64
	MaxPrice          *float64
	ServiceType       string
	ServiceMode       string
	EstimatedDuration int32
}

type PatchServiceInput struct {
	CategoryID        *uuid.UUID
	Name              *string
	Description       *string
	PricingMode       *string
	MinPrice          *float64
	MaxPrice          *float64
	ServiceType       *string
	ServiceMode       *string
	EstimatedDuration *int32
}

type UpdateServiceInput struct {
	ServiceID         uuid.UUID
	ShopID            uuid.UUID
	CategoryID        uuid.UUID
	Name              string
	Description       string
	PricingMode       string
	MinPrice          float64
	MaxPrice          *float64
	ServiceType       string
	ServiceMode       string
	EstimatedDuration int32
}

type ShopDetails struct {
	ShopProfile
	Services []ServiceItem `json:"services"`
}

type ShopSummaryItem struct {
	ID              uuid.UUID `json:"id"`
	Name            string    `json:"name"`
	ProfileImageURL string    `json:"profile_image_url,omitempty"`
	AddressLine     string    `json:"address_line"`
	Latitude        float64   `json:"latitude"`
	Longitude       float64   `json:"longitude"`
	ServiceMode     string    `json:"service_mode"`
	AverageRating   float64   `json:"average_rating"`
	ReviewCount     int32     `json:"review_count"`
	PriceMin        float64   `json:"price_min"`
	PriceMax        float64   `json:"price_max"`
}

type UpdateShopInput struct {
	UserID          uuid.UUID
	Name            string
	Description     string
	AddressLine     string
	Latitude        float64
	Longitude       float64
	ServiceMode     string
	ProfileImageURL string
	CoverImageURL   string
	CategoryIDs     *[]uuid.UUID
	Contacts        *[]ContactInput
	OperatingHours  *[]OperatingHourInput
}
