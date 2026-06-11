package invoice

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	ErrInvoiceNotFound = errors.New("invoice not found")
	ErrItemNotFound    = errors.New("invoice item not found")
	ErrFinalized       = errors.New("invoice is already finalized and cannot be modified")
	ErrForbidden       = errors.New("not authorized to perform this action")
	ErrNotCompleted    = errors.New("booking must be completed before finalizing the invoice")
)

type InvoiceItem struct {
	ID        uuid.UUID `json:"id"`
	InvoiceID uuid.UUID `json:"invoice_id"`
	Name      string    `json:"name"`
	Quantity  int       `json:"quantity"`
	UnitPrice string    `json:"unit_price"`
	SortOrder int       `json:"sort_order"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Invoice struct {
	ID        uuid.UUID     `json:"id"`
	Code      string        `json:"code"`
	BookingID uuid.UUID     `json:"booking_id"`
	Subtotal  string        `json:"subtotal"`
	Discount  string        `json:"discount"`
	Total     string        `json:"total"`
	Status    string        `json:"status"`
	Items     []InvoiceItem `json:"items"`
	CreatedAt time.Time     `json:"created_at"`
	UpdatedAt time.Time     `json:"updated_at"`
}

type AddItemInput struct {
	Name      string  `json:"name"       binding:"required"`
	Quantity  int     `json:"quantity"   binding:"required,min=1"`
	UnitPrice float64 `json:"unit_price" binding:"required,min=0"`
	SortOrder *int    `json:"sort_order"`
}

type EditItemInput struct {
	Name      *string  `json:"name"`
	Quantity  *int     `json:"quantity"`
	UnitPrice *float64 `json:"unit_price"`
	SortOrder *int     `json:"sort_order"`
}

type UpdateDiscountInput struct {
	Discount float64 `json:"discount" binding:"min=0"`
}
