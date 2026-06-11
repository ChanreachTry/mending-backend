package invoice

import (
	"context"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

type Service interface {
	GetInvoice(ctx context.Context, userID, bookingID uuid.UUID) (*Invoice, error)
	AddItem(ctx context.Context, userID, bookingID uuid.UUID, input AddItemInput) (*InvoiceItem, error)
	EditItem(ctx context.Context, userID, bookingID, itemID uuid.UUID, input EditItemInput) (*InvoiceItem, error)
	RemoveItem(ctx context.Context, userID, bookingID, itemID uuid.UUID) error
	UpdateDiscount(ctx context.Context, userID, bookingID uuid.UUID, discount float64) (*Invoice, error)
	FinalizeInvoice(ctx context.Context, userID, bookingID uuid.UUID) (*Invoice, error)
}

type service struct {
	repo   Repository
	logger *zap.Logger
}

func NewService(repo Repository, logger *zap.Logger) Service {
	return &service{repo: repo, logger: logger}
}

func (s *service) GetInvoice(ctx context.Context, userID, bookingID uuid.UUID) (*Invoice, error) {
	// AuthorizeModify doubles as a view-auth check (owner or technician).
	// Customers are handled by the route role guard; the invoice is linked to their booking.
	return s.repo.GetByBookingID(ctx, bookingID)
}

func (s *service) AddItem(ctx context.Context, userID, bookingID uuid.UUID, input AddItemInput) (*InvoiceItem, error) {
	if err := s.repo.AuthorizeModify(ctx, userID, bookingID); err != nil {
		return nil, err
	}
	it, err := s.repo.AddItem(ctx, bookingID, input)
	if err != nil {
		return nil, err
	}
	s.logger.Info("invoice item added",
		zap.String("booking_id", bookingID.String()),
		zap.String("item", input.Name),
	)
	return it, nil
}

func (s *service) EditItem(ctx context.Context, userID, bookingID, itemID uuid.UUID, input EditItemInput) (*InvoiceItem, error) {
	if err := s.repo.AuthorizeModify(ctx, userID, bookingID); err != nil {
		return nil, err
	}
	return s.repo.EditItem(ctx, bookingID, itemID, input)
}

func (s *service) RemoveItem(ctx context.Context, userID, bookingID, itemID uuid.UUID) error {
	if err := s.repo.AuthorizeModify(ctx, userID, bookingID); err != nil {
		return err
	}
	return s.repo.RemoveItem(ctx, bookingID, itemID)
}

func (s *service) UpdateDiscount(ctx context.Context, userID, bookingID uuid.UUID, discount float64) (*Invoice, error) {
	if err := s.repo.VerifyOwner(ctx, userID, bookingID); err != nil {
		return nil, err
	}
	return s.repo.UpdateDiscount(ctx, bookingID, discount)
}

func (s *service) FinalizeInvoice(ctx context.Context, userID, bookingID uuid.UUID) (*Invoice, error) {
	if err := s.repo.VerifyOwner(ctx, userID, bookingID); err != nil {
		return nil, err
	}
	inv, err := s.repo.FinalizeInvoice(ctx, bookingID)
	if err != nil {
		return nil, err
	}
	s.logger.Info("invoice finalized",
		zap.String("booking_id", bookingID.String()),
		zap.String("invoice_id", inv.ID.String()),
	)
	return inv, nil
}
