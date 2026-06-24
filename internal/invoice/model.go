package invoice

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	ErrInvoiceNotFound         = errors.New("invoice not found")
	ErrFinalized               = errors.New("invoice is already finalized and cannot be modified")
	ErrForbidden               = errors.New("not authorized to perform this action")
	ErrNotCompleted            = errors.New("booking must be completed before finalizing the invoice")
	ErrNotEditableByTechnician = errors.New("invoice can only be edited by a technician while the booking is in checking status")
	ErrUnpricedItems           = errors.New("invoice has items without a price set; ask the shop owner to set prices before finalizing")
)

// unsetUnitPrice marks an invoice item whose price has not been set by the
// shop owner yet — used for custom items technicians add during checking, so
// the frontend can render "Owner to price" instead of a real $0.00 price.
const unsetUnitPrice = -1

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

// ReplaceItemInput is one line item in a full invoice item-list replacement.
type ReplaceItemInput struct {
	Name      string  `json:"name"       binding:"required"`
	Quantity  int     `json:"quantity"   binding:"required,min=1"`
	UnitPrice float64 `json:"unit_price" binding:"min=-1"`
}

// ReplaceItemsInput carries the full desired item list and discount for
// PUT /bookings/:id/invoice/items submitted by the shop owner. The invoice
// editor always submits its complete draft rather than diffing individual
// line changes, so the backend clears existing items and re-inserts this
// list atomically.
type ReplaceItemsInput struct {
	Items    []ReplaceItemInput `json:"items"`
	Discount float64            `json:"discount" binding:"min=0"`
}

// TechnicianReplaceItemInput is one line item in a technician's invoice edit.
// Technicians may add/rename/remove custom items and adjust quantities, but
// never set prices: ID (when it matches an existing item) tells the backend
// to preserve that item's current price; items with no match (newly added)
// are inserted with the unset-price sentinel for the shop owner to fill in.
type TechnicianReplaceItemInput struct {
	ID       *uuid.UUID `json:"id,omitempty"`
	Name     string     `json:"name" binding:"required"`
	Quantity int        `json:"quantity" binding:"required,min=1"`
}

// TechnicianReplaceItemsInput carries the full desired item list for
// PUT /bookings/:id/invoice/items submitted by a technician. Discount is
// owner-only and is left untouched by this path.
type TechnicianReplaceItemsInput struct {
	Items []TechnicianReplaceItemInput `json:"items"`
}

// NotifyParties holds the identifiers needed to fan out notifications/emails
// after an invoice mutation, without pulling in the full booking package.
type NotifyParties struct {
	CustomerID        uuid.UUID
	OwnerUserID       uuid.UUID
	TechnicianUserIDs []uuid.UUID
	Code              string
	ShopName          string
}
