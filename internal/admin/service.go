package admin

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/email"
	"github.com/ChanreachTry/mending-backend/internal/notification"
)

type Service interface {
	ListRegistrations(ctx context.Context, status string, limit, offset int) ([]RegistrationListItem, int64, error)
	GetRegistrationDetail(ctx context.Context, registrationID uuid.UUID) (*RegistrationDetail, error)
	ApproveRegistration(ctx context.Context, input ReviewInput) error
	RejectRegistration(ctx context.Context, input ReviewInput) error
}

type service struct {
	repo   Repository
	hub    *notification.Hub
	mailer *email.Mailer
	logger *zap.Logger
}

func NewService(repo Repository, hub *notification.Hub, mailer *email.Mailer, logger *zap.Logger) Service {
	return &service{repo: repo, hub: hub, mailer: mailer, logger: logger}
}

func (s *service) ListRegistrations(ctx context.Context, status string, limit, offset int) ([]RegistrationListItem, int64, error) {
	return s.repo.ListRegistrations(ctx, status, limit, offset)
}

func (s *service) GetRegistrationDetail(ctx context.Context, registrationID uuid.UUID) (*RegistrationDetail, error) {
	return s.repo.GetRegistrationDetail(ctx, registrationID)
}

func (s *service) ApproveRegistration(ctx context.Context, input ReviewInput) error {
	data, err := s.repo.ApproveRegistration(ctx, input)
	if err != nil {
		return err
	}

	s.hub.Publish(data.OwnerID, notification.Event{
		ID:    data.RegistrationID.String(),
		Type:  "shop_registration_approved",
		Title: "Shop Registration Approved",
		Body:  fmt.Sprintf("Your shop '%s' has been approved!", data.ShopName),
		Metadata: []byte(fmt.Sprintf(`{"registration_id":%q,"shop_name":%q}`,
			data.RegistrationID, data.ShopName)),
	})

	if data.OwnerEmail != "" {
		go s.sendOwnerEmail(data, true, "")
	}
	return nil
}

func (s *service) RejectRegistration(ctx context.Context, input ReviewInput) error {
	data, err := s.repo.RejectRegistration(ctx, input)
	if err != nil {
		return err
	}

	s.hub.Publish(data.OwnerID, notification.Event{
		ID:    data.RegistrationID.String(),
		Type:  "shop_registration_rejected",
		Title: "Shop Registration Not Approved",
		Body:  fmt.Sprintf("Your shop '%s' registration was not approved. Reason: %s", data.ShopName, input.Reason),
		Metadata: []byte(fmt.Sprintf(`{"registration_id":%q,"shop_name":%q}`,
			data.RegistrationID, data.ShopName)),
	})

	if data.OwnerEmail != "" {
		go s.sendOwnerEmail(data, false, input.Reason)
	}
	return nil
}

func (s *service) sendOwnerEmail(data *ReviewNotifyData, approved bool, reason string) {
	var subject, body string
	if approved {
		subject = fmt.Sprintf("Your shop '%s' has been approved", data.ShopName)
		body = fmt.Sprintf(`
<p>Congratulations, %s!</p>
<p>Your shop registration for <strong>%s</strong> has been approved.</p>
<p>You can now log in and start managing your shop.</p>`,
			data.OwnerName, data.ShopName)
	} else {
		subject = fmt.Sprintf("Your shop '%s' registration was not approved", data.ShopName)
		body = fmt.Sprintf(`
<p>Dear %s,</p>
<p>Your shop registration for <strong>%s</strong> has not been approved at this time.</p>
<p><strong>Reason:</strong> %s</p>
<p>You may review the feedback and submit a new registration request once you have addressed the issues.</p>`,
			data.OwnerName, data.ShopName, reason)
	}

	if err := s.mailer.Send([]string{data.OwnerEmail}, subject, body); err != nil {
		s.logger.Error("failed to send owner review email",
			zap.String("owner_id", data.OwnerID.String()),
			zap.Error(err),
		)
	}
}
