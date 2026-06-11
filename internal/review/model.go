package review

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	ErrReviewNotFound      = errors.New("review not found")
	ErrReviewExists        = errors.New("you have already reviewed this booking")
	ErrReplyExists         = errors.New("a reply already exists for this review")
	ErrReplyNotFound       = errors.New("reply not found")
	ErrImageNotFound       = errors.New("review image not found")
	ErrForbidden           = errors.New("not authorized to perform this action")
	ErrBookingNotFound     = errors.New("booking not found")
	ErrNotReviewable       = errors.New("only completed bookings can be reviewed")
)

type ReviewImage struct {
	ID         uuid.UUID `json:"id"`
	ReviewID   uuid.UUID `json:"review_id"`
	ImageURL   string    `json:"image_url"`
	SortOrder  int       `json:"sort_order"`
	UploadedAt time.Time `json:"uploaded_at"`
}

type ReviewReply struct {
	ID        uuid.UUID `json:"id"`
	ReviewID  uuid.UUID `json:"review_id"`
	OwnerID   uuid.UUID `json:"owner_id"`
	Comment   string    `json:"comment"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Review struct {
	ID           uuid.UUID    `json:"id"`
	BookingID    *uuid.UUID   `json:"booking_id,omitempty"`
	ShopID       uuid.UUID    `json:"shop_id"`
	ReviewerID   *uuid.UUID   `json:"reviewer_id,omitempty"`
	ReviewerName *string      `json:"reviewer_name,omitempty"`
	Rating       int          `json:"rating"`
	Comment      *string      `json:"comment,omitempty"`
	Images       []ReviewImage `json:"images"`
	Reply        *ReviewReply `json:"reply,omitempty"`
	CreatedAt    time.Time    `json:"created_at"`
	UpdatedAt    time.Time    `json:"updated_at"`
}

type ReviewFilter struct {
	Page     int
	PageSize int
}

type CreateReviewInput struct {
	Rating  int     `json:"rating"  binding:"required,min=1,max=5"`
	Comment *string `json:"comment"`
}

type EditReviewInput struct {
	Rating  int     `json:"rating"  binding:"required,min=1,max=5"`
	Comment *string `json:"comment"`
}

type AddImageInput struct {
	ImageURL  string `json:"image_url" binding:"required"`
	SortOrder *int   `json:"sort_order"`
}

type CreateReplyInput struct {
	Comment string `json:"comment" binding:"required"`
}

type EditReplyInput struct {
	Comment string `json:"comment" binding:"required"`
}
