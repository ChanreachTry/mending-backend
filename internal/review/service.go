package review

import (
	"context"
	"fmt"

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

func (s *service) notify(userID uuid.UUID, event notification.Event) {
	if err := s.repo.CreateNotification(context.Background(), userID, event.Role, event.Type, event.Title, event.Body, event.Metadata); err != nil {
		s.logger.Error("failed to persist review notification",
			zap.String("user_id", userID.String()),
			zap.String("type", event.Type),
			zap.Error(err),
		)
	}
	go s.hub.Publish(userID, event)
}

// notifyOwner tells the shop owner about a review change on their shop —
// the owner doesn't make these changes themselves, so they'd otherwise have
// no signal a review was created, edited, or removed.
func (s *service) notifyOwner(ctx context.Context, shopID, bookingID uuid.UUID, eventType, title, body string) {
	ownerUserID, err := s.repo.GetShopOwnerUserID(ctx, shopID)
	if err != nil {
		s.logger.Error("failed to fetch shop owner for review notification", zap.Error(err))
		return
	}
	s.notify(ownerUserID, notification.Event{
		ID:       bookingID.String(),
		Role:     "shop_owner",
		Type:     eventType,
		Title:    title,
		Body:     body,
		Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID)),
	})
}

func (s *service) ListShopReviews(ctx context.Context, shopID uuid.UUID, f ReviewFilter) ([]Review, int64, error) {
	return s.repo.ListShopReviews(ctx, shopID, f)
}

func (s *service) GetByBookingID(ctx context.Context, bookingID uuid.UUID) (*Review, error) {
	return s.repo.GetByBookingID(ctx, bookingID)
}

func (s *service) CreateReview(ctx context.Context, customerID, bookingID uuid.UUID, rating int, comment *string, isAnonymous bool, imageURLs []string) (*Review, error) {
	rv, err := s.repo.CreateReview(ctx, customerID, bookingID, rating, comment, isAnonymous, imageURLs)
	if err != nil {
		return nil, err
	}

	reviewerName := "A customer"
	if !isAnonymous && rv.ReviewerName != nil && *rv.ReviewerName != "" {
		reviewerName = *rv.ReviewerName
	}
	s.notifyOwner(ctx, rv.ShopID, bookingID, "review_created", "New Review",
		fmt.Sprintf("%s left a %d-star review for your shop.", reviewerName, rating))

	return rv, nil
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

	reviewerName := "A customer"
	if !isAnonymous && rv.ReviewerName != nil && *rv.ReviewerName != "" {
		reviewerName = *rv.ReviewerName
	}
	s.notifyOwner(ctx, rv.ShopID, bookingID, "review_updated", "Review Updated",
		fmt.Sprintf("%s updated their review for your shop to %d stars.", reviewerName, rating))

	return rv, nil
}

func (s *service) DeleteReview(ctx context.Context, customerID, bookingID uuid.UUID) error {
	urls, shopID, err := s.repo.DeleteReview(ctx, bookingID, customerID)
	if err != nil {
		return err
	}
	for _, url := range urls {
		if err := s.store.DeleteByURL(ctx, url); err != nil {
			s.logger.Warn("failed to delete review image from storage",
				zap.String("url", url), zap.Error(err))
		}
	}

	s.notifyOwner(ctx, shopID, bookingID, "review_deleted", "Review Removed",
		"A customer removed their review for your shop.")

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
