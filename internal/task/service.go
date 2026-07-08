package task

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/notification"
)

type Service interface {
	ListMyTasks(ctx context.Context, userID uuid.UUID, f TaskFilter) ([]TaskSummary, int64, error)
	GetMyTask(ctx context.Context, userID, bookingID uuid.UUID) (*TaskDetail, error)
	UpdateTaskStatus(ctx context.Context, userID, bookingID uuid.UUID, newStatus, note string) error
	GetRepairReport(ctx context.Context, userID, bookingID uuid.UUID) (*RepairReport, error)
	SubmitRepairReport(ctx context.Context, userID, bookingID uuid.UUID, summary string, imageURLsByService map[uuid.UUID][]string) error
	AddNote(ctx context.Context, userID, bookingID uuid.UUID, note string) (*StatusLog, error)
}

type service struct {
	repo   Repository
	hub    *notification.Hub
	logger *zap.Logger
}

func NewService(repo Repository, hub *notification.Hub, logger *zap.Logger) Service {
	return &service{repo: repo, hub: hub, logger: logger}
}

func (s *service) resolveTechnician(ctx context.Context, userID uuid.UUID) (uuid.UUID, error) {
	techID, err := s.repo.GetTechnicianID(ctx, userID)
	if err != nil {
		return uuid.Nil, err
	}
	return techID, nil
}

func (s *service) ListMyTasks(ctx context.Context, userID uuid.UUID, f TaskFilter) ([]TaskSummary, int64, error) {
	techID, err := s.resolveTechnician(ctx, userID)
	if err != nil {
		return nil, 0, err
	}
	return s.repo.ListTasks(ctx, techID, f)
}

func (s *service) GetMyTask(ctx context.Context, userID, bookingID uuid.UUID) (*TaskDetail, error) {
	techID, err := s.resolveTechnician(ctx, userID)
	if err != nil {
		return nil, err
	}
	return s.repo.GetTaskDetail(ctx, bookingID, techID)
}

func (s *service) UpdateTaskStatus(ctx context.Context, userID, bookingID uuid.UUID, newStatus, note string) error {
	techID, err := s.resolveTechnician(ctx, userID)
	if err != nil {
		return err
	}
	if err := s.repo.UpdateTaskStatus(ctx, bookingID, techID, newStatus, note); err != nil {
		return err
	}
	s.logger.Info("task status updated",
		zap.String("booking_id", bookingID.String()),
		zap.String("new_status", newStatus),
	)
	return nil
}

func (s *service) GetRepairReport(ctx context.Context, userID, bookingID uuid.UUID) (*RepairReport, error) {
	techID, err := s.resolveTechnician(ctx, userID)
	if err != nil {
		return nil, err
	}
	return s.repo.GetRepairReport(ctx, bookingID, techID)
}

func (s *service) AddNote(ctx context.Context, userID, bookingID uuid.UUID, note string) (*StatusLog, error) {
	techID, err := s.resolveTechnician(ctx, userID)
	if err != nil {
		return nil, err
	}
	sl, err := s.repo.AddNote(ctx, bookingID, techID, note)
	if err != nil {
		return nil, err
	}

	customerID, _, perr := s.repo.GetCustomerIDAndCode(ctx, bookingID)
	if perr != nil {
		s.logger.Error("failed to fetch booking customer for note notification", zap.Error(perr))
		return sl, nil
	}
	techName, _ := s.repo.GetTechnicianName(ctx, techID)
	if techName == "" {
		techName = "Technician"
	}
	sl.TechnicianName = &techName
	s.notify(customerID, notification.Event{
		ID:       bookingID.String(),
		Role:     "customer",
		Type:     "booking_note_added",
		Title:    "New Message From Technician",
		Body:     fmt.Sprintf("%s: %s", techName, note),
		Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID)),
	})

	if ownerUserID, oerr := s.repo.GetShopOwnerUserIDForBooking(ctx, bookingID); oerr == nil {
		s.notify(ownerUserID, notification.Event{
			ID:       bookingID.String(),
			Role:     "shop_owner",
			Type:     "booking_note_added",
			Title:    "New Message On Booking",
			Body:     fmt.Sprintf("%s: %s", techName, note),
			Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID)),
		})
	} else {
		s.logger.Error("failed to fetch shop owner for note notification", zap.Error(oerr))
	}

	// Also tell any other technician co-assigned to this booking — otherwise
	// their task detail page has no way to know a note was added until they
	// manually refresh.
	if techUserIDs, terr := s.repo.GetAssignedTechnicianUserIDs(ctx, bookingID); terr == nil {
		for _, techUserID := range techUserIDs {
			if techUserID == userID {
				continue
			}
			s.notify(techUserID, notification.Event{
				ID:       bookingID.String(),
				Role:     "technician",
				Type:     "booking_note_added",
				Title:    "New Message On Task",
				Body:     fmt.Sprintf("%s: %s", techName, note),
				Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID)),
			})
		}
	} else {
		s.logger.Error("failed to fetch co-assigned technicians for note notification", zap.Error(terr))
	}

	return sl, nil
}

func (s *service) notify(userID uuid.UUID, event notification.Event) {
	if err := s.repo.CreateNotification(context.Background(), userID, event.Role, event.Type, event.Title, event.Body, event.Metadata); err != nil {
		s.logger.Error("failed to persist note notification",
			zap.String("user_id", userID.String()),
			zap.String("type", event.Type),
			zap.Error(err),
		)
	}
	go s.hub.Publish(userID, event)
}

func (s *service) SubmitRepairReport(ctx context.Context, userID, bookingID uuid.UUID, summary string, imageURLsByService map[uuid.UUID][]string) error {
	techID, err := s.resolveTechnician(ctx, userID)
	if err != nil {
		return err
	}
	if err := s.repo.SubmitRepairReport(ctx, bookingID, techID, summary, imageURLsByService); err != nil {
		return err
	}
	s.logger.Info("repair report submitted", zap.String("booking_id", bookingID.String()))
	return nil
}
