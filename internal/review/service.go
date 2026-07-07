package review

import (
	"context"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/notification"
	"github.com/ChanreachTry/mending-backend/internal/storage"
)

type Service interface {
	ListShopReviews(ctx context.Context, shopID uuid.UUID, f ReviewFilter) ([]Review, int64, error)
	GetByBookingID(ctx context.Context, bookingID uuid.UUID) (*Review, error)

	CreateReview(ctx context.Context, customerID, bookingID uuid.UUID, rating int, comment *string, isAnonymous bool, imageURLs []string) (*Review, error)
	UpdateReview(ctx context.Context, customerID, bookingID uuid.UUID, rating int, comment *string, isAnonymous bool, removeImageIDs []uuid.UUID, newImageURLs []string) (*Review, error)
	DeleteReview(ctx context.Context, customerID, bookingID uuid.UUID) error

	CreateReply(ctx context.Context, ownerID, bookingID uuid.UUID, comment string) (*ReviewReply, error)
	UpdateReply(ctx context.Context, ownerID, bookingID uuid.UUID, comment string) (*ReviewReply, error)
	DeleteReply(ctx context.Context, ownerID, bookingID uuid.UUID) error
}

type service struct {
	repo   Repository
	store  storage.Storage
	hub    *notification.Hub
	logger *zap.Logger
}

func NewService(repo Repository, store storage.Storage, hub *notification.Hub, logger *zap.Logger) Service {
	return &service{repo: repo, store: store, hub: hub, logger: logger}
}

func (s *service) ListShopReviews(ctx context.Context, shopID uuid.UUID, f ReviewFilter) ([]Review, int64, error) {
	return s.repo.ListShopReviews(ctx, shopID, f)
}

func (s *service) GetByBookingID(ctx context.Context, bookingID uuid.UUID) (*Review, error) {
	return s.repo.GetByBookingID(ctx, bookingID)
}

func (s *service) CreateReview(ctx context.Context, customerID, bookingID uuid.UUID, rating int, comment *string, isAnonymous bool, imageURLs []string) (*Review, error) {
	return s.repo.CreateReview(ctx, customerID, bookingID, rating, comment, isAnonymous, imageURLs)
}

func (s *service) UpdateReview(ctx context.Context, customerID, bookingID uuid.UUID, rating int, comment *string, isAnonymous bool, removeImageIDs []uuid.UUID, newImageURLs []string) (*Review, error) {
	rv, removedURLs, err := s.repo.UpdateReview(ctx, bookingID, customerID, rating, comment, isAnonymous, removeImageIDs, newImageURLs)
	if err != nil {
		return nil, err
	}
	for _, url := range removedURLs {
		if err := s.store.DeleteByURL(ctx, url); err != nil {
			s.logger.Warn("failed to delete review image from storage",
				zap.String("url", url), zap.Error(err))
		}
	}

	return rv, nil
}

func (s *service) DeleteReview(ctx context.Context, customerID, bookingID uuid.UUID) error {
	urls, _, err := s.repo.DeleteReview(ctx, bookingID, customerID)
	if err != nil {
		return err
	}
	for _, url := range urls {
		if err := s.store.DeleteByURL(ctx, url); err != nil {
			s.logger.Warn("failed to delete review image from storage",
				zap.String("url", url), zap.Error(err))
		}
	}

	return nil
}

func (s *service) CreateReply(ctx context.Context, ownerID, bookingID uuid.UUID, comment string) (*ReviewReply, error) {
	return s.repo.CreateReply(ctx, bookingID, ownerID, comment)
}

func (s *service) UpdateReply(ctx context.Context, ownerID, bookingID uuid.UUID, comment string) (*ReviewReply, error) {
	return s.repo.UpdateReply(ctx, bookingID, ownerID, comment)
}

func (s *service) DeleteReply(ctx context.Context, ownerID, bookingID uuid.UUID) error {
	return s.repo.DeleteReply(ctx, bookingID, ownerID)
}
