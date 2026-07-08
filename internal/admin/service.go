package admin

import (
	"context"
	"fmt"
	"html/template"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/config"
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
	srv    *config.ServerConfig
	logger *zap.Logger
}

func NewService(repo Repository, hub *notification.Hub, mailer *email.Mailer, srv *config.ServerConfig, logger *zap.Logger) Service {
	return &service{repo: repo, hub: hub, mailer: mailer, srv: srv, logger: logger}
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
		Role:  "shop_owner",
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
		Role:  "shop_owner",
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
	var (
		subject, title, subtitle, ctaLabel, ctaURL string
		body, infoNote                             template.HTML
	)
	if approved {
		subject = fmt.Sprintf("Your shop '%s' has been approved", data.ShopName)
		title = "Shop Registration Approved"
		subtitle = data.ShopName + " is now live on Mending"
		body = template.HTML(fmt.Sprintf(`
<p>Congratulations, %s!</p>
<p>Your shop registration for <strong>%s</strong> has been approved. You can now log in and start managing your shop.</p>`,
			data.OwnerName, data.ShopName))
		ctaLabel = "Go to Shop Dashboard"
		ctaURL = s.srv.FrontendURL + "/shop-owner"
	} else {
		subject = fmt.Sprintf("Your shop '%s' registration was not approved", data.ShopName)
		title = "Registration Not Approved"
		subtitle = data.ShopName
		body = template.HTML(fmt.Sprintf(`
<p>Dear %s,</p>
<p>Your shop registration for <strong>%s</strong> has not been approved at this time.</p>
<p>You may review the feedback below and submit a new registration request once you have addressed the issues.</p>`,
			data.OwnerName, data.ShopName))
		infoNote = template.HTML(fmt.Sprintf(`<strong>Reason:</strong> %s`, reason))
		ctaLabel = "View Status & Resubmit"
		ctaURL = s.srv.FrontendURL + "/shop-owner/onboarding/status"
	}

	html, err := email.Render(email.TemplateData{
		Title:        title,
		Subtitle:     subtitle,
		Body:         body,
		InfoNote:     infoNote,
		CTALabel:     ctaLabel,
		CTAURL:       ctaURL,
		AssetBaseURL: s.srv.FrontendURL,
	})
	if err != nil {
		s.logger.Error("failed to render owner review email", zap.Error(err))
		return
	}

	if err := s.mailer.SendThreaded([]string{data.OwnerEmail}, subject, html, "registration-"+data.RegistrationID.String()); err != nil {
		s.logger.Error("failed to send owner review email",
			zap.String("owner_id", data.OwnerID.String()),
			zap.Error(err),
		)
	}
}
