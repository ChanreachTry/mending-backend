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
	AddReportImage(ctx context.Context, userID, bookingID, bookingServiceID uuid.UUID, imageURL string) (*ReportImage, error)
	UpdateRepairSummary(ctx context.Context, userID, bookingID uuid.UUID, summary string) (*RepairReport, error)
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

func (s *service) AddReportImage(ctx context.Context, userID, bookingID, bookingServiceID uuid.UUID, imageURL string) (*ReportImage, error) {
	techID, err := s.resolveTechnician(ctx, userID)
	if err != nil {
		return nil, err
	}
	img, err := s.repo.AddReportImage(ctx, bookingID, bookingServiceID, techID, imageURL)
	if err != nil {
		return nil, err
	}
	s.logger.Info("report image added",
		zap.String("booking_id", bookingID.String()),
		zap.String("service_id", bookingServiceID.String()),
	)
	return img, nil
}

func (s *service) UpdateRepairSummary(ctx context.Context, userID, bookingID uuid.UUID, summary string) (*RepairReport, error) {
	techID, err := s.resolveTechnician(ctx, userID)
	if err != nil {
		return nil, err
	}
	rr, err := s.repo.UpdateRepairSummary(ctx, bookingID, techID, summary)
	if err != nil {
		return nil, err
	}
	s.logger.Info("repair summary updated",
		zap.String("booking_id", bookingID.String()),
		zap.String("report_id", fmt.Sprintf("%s", rr.ID)),
	)
	return rr, nil
}
