package invoice

import (
	"context"
	"fmt"
	"html/template"
	"strconv"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/email"
	"github.com/ChanreachTry/mending-backend/internal/notification"
)

type Service interface {
	GetInvoice(ctx context.Context, userID, bookingID uuid.UUID) (*Invoice, error)
	ReplaceItems(ctx context.Context, userID, bookingID uuid.UUID, items []ReplaceItemInput, discount float64) (*Invoice, error)
	ReplaceItemsAsTechnician(ctx context.Context, userID, bookingID uuid.UUID, items []TechnicianReplaceItemInput) (*Invoice, error)
	FinalizeInvoice(ctx context.Context, userID, bookingID uuid.UUID) (*Invoice, error)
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

func (s *service) notify(userID uuid.UUID, event notification.Event) {
	if err := s.repo.CreateNotification(context.Background(), userID, event.Role, event.Type, event.Title, event.Body, event.Metadata); err != nil {
		s.logger.Error("failed to persist invoice notification",
			zap.String("user_id", userID.String()),
			zap.String("type", event.Type),
			zap.Error(err),
		)
	}
	go s.hub.Publish(userID, event)
}

// notifyInvoiceEdited tells whichever side didn't make the edit — the shop
// owner when a technician edits, or every assigned technician when the
// owner edits — so a routine line-item/discount change is never silent to
// the other party that relies on the invoice being accurate.
func (s *service) notifyInvoiceEdited(ctx context.Context, bookingID, actorUserID uuid.UUID) {
	parties, err := s.repo.GetNotifyParties(ctx, bookingID)
	if err != nil {
		s.logger.Error("failed to fetch booking parties for invoice notification", zap.Error(err))
		return
	}

	metadata := []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID))
	if actorUserID == parties.OwnerUserID {
		for _, techUserID := range parties.TechnicianUserIDs {
			s.notify(techUserID, notification.Event{
				ID:       bookingID.String(),
				Role:     "technician",
				Type:     "invoice_updated",
				Title:    "Invoice Updated",
				Body:     fmt.Sprintf("The shop owner updated the invoice for booking %s.", parties.Code),
				Metadata: metadata,
			})
		}
		s.notify(parties.CustomerID, notification.Event{
			ID:       bookingID.String(),
			Role:     "customer",
			Type:     "invoice_updated",
			Title:    "Invoice Updated",
			Body:     fmt.Sprintf("The invoice for your booking %s has been updated.", parties.Code),
			Metadata: metadata,
		})
		return
	}
	s.notify(parties.OwnerUserID, notification.Event{
		ID:       bookingID.String(),
		Role:     "shop_owner",
		Type:     "invoice_updated",
		Title:    "Invoice Updated",
		Body:     fmt.Sprintf("The technician updated the invoice for booking %s.", parties.Code),
		Metadata: metadata,
	})
	for _, techUserID := range parties.TechnicianUserIDs {
		if techUserID == actorUserID {
			continue
		}
		s.notify(techUserID, notification.Event{
			ID:       bookingID.String(),
			Role:     "technician",
			Type:     "invoice_updated",
			Title:    "Invoice Updated",
			Body:     fmt.Sprintf("A co-assigned technician updated the invoice for booking %s.", parties.Code),
			Metadata: metadata,
		})
	}
	s.notify(parties.CustomerID, notification.Event{
		ID:       bookingID.String(),
		Role:     "customer",
		Type:     "invoice_updated",
		Title:    "Invoice Updated",
		Body:     fmt.Sprintf("The invoice for your booking %s has been updated.", parties.Code),
		Metadata: metadata,
	})
}

func (s *service) GetInvoice(ctx context.Context, userID, bookingID uuid.UUID) (*Invoice, error) {
	// Role guard at the route level (customer/shop_owner/technician) already
	// restricts this to parties on the booking the invoice is linked to.
	return s.repo.GetByBookingID(ctx, bookingID)
}

func (s *service) ReplaceItems(ctx context.Context, userID, bookingID uuid.UUID, items []ReplaceItemInput, discount float64) (*Invoice, error) {
	if err := s.repo.VerifyOwner(ctx, userID, bookingID); err != nil {
		return nil, err
	}
	inv, err := s.repo.ReplaceItems(ctx, bookingID, items, discount)
	if err != nil {
		return nil, err
	}
	s.logger.Info("invoice items replaced",
		zap.String("booking_id", bookingID.String()),
		zap.Int("item_count", len(items)),
	)
	s.notifyInvoiceEdited(ctx, bookingID, userID)
	return inv, nil
}

func (s *service) ReplaceItemsAsTechnician(ctx context.Context, userID, bookingID uuid.UUID, items []TechnicianReplaceItemInput) (*Invoice, error) {
	if err := s.repo.VerifyTechnician(ctx, userID, bookingID); err != nil {
		return nil, err
	}
	inv, err := s.repo.ReplaceItemsAsTechnician(ctx, bookingID, items)
	if err != nil {
		return nil, err
	}
	s.logger.Info("invoice items replaced by technician",
		zap.String("booking_id", bookingID.String()),
		zap.Int("item_count", len(items)),
	)
	s.notifyInvoiceEdited(ctx, bookingID, userID)
	return inv, nil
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

	parties, perr := s.repo.GetNotifyParties(ctx, bookingID)
	if perr != nil {
		s.logger.Error("failed to fetch booking parties for invoice finalized notification", zap.Error(perr))
		return inv, nil
	}

	metadata := []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID))
	s.notify(parties.CustomerID, notification.Event{
		ID:       bookingID.String(),
		Role:     "customer",
		Type:     "invoice_finalized",
		Title:    "Invoice Finalized",
		Body:     fmt.Sprintf("The invoice for booking %s has been finalized.", parties.Code),
		Metadata: metadata,
	})
	for _, techUserID := range parties.TechnicianUserIDs {
		s.notify(techUserID, notification.Event{
			ID:       bookingID.String(),
			Role:     "technician",
			Type:     "invoice_finalized",
			Title:    "Invoice Finalized",
			Body:     fmt.Sprintf("The invoice for booking %s has been finalized. You can now begin repair work.", parties.Code),
			Metadata: metadata,
		})
	}

	go s.sendInvoiceFinalizedEmail(parties, inv)
	go s.sendTechnicianInvoiceFinalizedEmail(parties, inv)

	return inv, nil
}

// sendInvoiceFinalizedEmail tells the customer the price is locked in. The
// shop owner is the actor (no email needed) and technicians only get
// in-app notifications, consistent with the rest of the app.
func (s *service) sendInvoiceFinalizedEmail(parties NotifyParties, inv *Invoice) {
	customerEmail, customerName, err := s.repo.GetUserNameAndEmail(context.Background(), parties.CustomerID)
	if err != nil || customerEmail == "" {
		s.logger.Error("failed to fetch customer email for invoice finalized notification",
			zap.String("booking_id", inv.BookingID.String()),
			zap.Error(err),
		)
		return
	}
	if customerName == "" {
		customerName = "there"
	}

	itemRows := ""
	for _, item := range inv.Items {
		unitPrice, _ := strconv.ParseFloat(item.UnitPrice, 64)
		isUnpriced := unitPrice < 0

		priceLabel := fmt.Sprintf("$%.2f", unitPrice)
		subtotalLabel := fmt.Sprintf("$%.2f", unitPrice*float64(item.Quantity))
		if isUnpriced {
			priceLabel = "Owner to price"
			subtotalLabel = "Owner to price"
		}

		if item.IsCancelled {
			itemRows += fmt.Sprintf(`
      <tr>
        <td style="padding:10px 0; border-bottom:1px solid #e2e8f0; vertical-align:top;">
          <span style="display:block; color:#94a3b8; font-size:14px; font-weight:600; text-decoration:line-through;">%s</span>
          <span style="display:block; color:#64748b; font-size:12px; margin-top:2px;">Qty %d &times; %s</span>
        </td>
        <td style="padding:10px 0; border-bottom:1px solid #e2e8f0; color:#f43f5e; font-size:14px; font-weight:600; text-align:right; vertical-align:top;">Cancelled</td>
      </tr>`,
				template.HTMLEscapeString(item.Name), item.Quantity, priceLabel)
			continue
		}

		itemRows += fmt.Sprintf(`
      <tr>
        <td style="padding:10px 0; border-bottom:1px solid #e2e8f0; vertical-align:top;">
          <span style="display:block; color:#0f172a; font-size:14px; font-weight:600;">%s</span>
          <span style="display:block; color:#64748b; font-size:12px; margin-top:2px;">Qty %d &times; %s</span>
        </td>
        <td style="padding:10px 0; border-bottom:1px solid #e2e8f0; color:#0f172a; font-size:14px; font-weight:600; text-align:right; vertical-align:top;">%s</td>
      </tr>`,
			template.HTMLEscapeString(item.Name), item.Quantity, priceLabel, subtotalLabel)
	}

	subtotalVal, _ := strconv.ParseFloat(inv.Subtotal, 64)
	discountVal, _ := strconv.ParseFloat(inv.Discount, 64)
	totalVal, _ := strconv.ParseFloat(inv.Total, 64)

	body := template.HTML(fmt.Sprintf(`
<p style="margin:0 0 16px 0; color:#334155; font-size:15px; line-height:1.6;">Hello %s,</p>
<p style="margin:0 0 20px 0; color:#334155; font-size:15px; line-height:1.6;">
  The invoice for your booking <strong>%s</strong> at <strong>%s</strong> has been finalized.
</p>

<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background-color:#f8fafc; border-radius:14px; margin-bottom:24px;">
  <tr><td style="padding:18px 20px;">
    <table role="presentation" width="100%%" cellpadding="0" cellspacing="0">
      <tr><td style="padding:4px 0; color:#64748b; font-size:13px;">Booking Code</td><td style="padding:4px 0; color:#0f172a; font-size:13px; font-weight:600; text-align:right;">%s</td></tr>
      <tr><td style="padding:4px 0; color:#64748b; font-size:13px;">Shop</td><td style="padding:4px 0; color:#0f172a; font-size:13px; font-weight:600; text-align:right;">%s</td></tr>
      <tr><td style="padding:4px 0; color:#64748b; font-size:13px;">Invoice</td><td style="padding:4px 0; color:#0f172a; font-size:13px; font-weight:600; text-align:right;">%s</td></tr>
    </table>
  </td></tr>
</table>

<p style="margin:0 0 8px 0; color:#64748b; font-size:12px; font-weight:700; text-transform:uppercase; letter-spacing:0.08em;">Invoice Items</p>
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0">
  %s
  <tr>
    <td style="padding:10px 0 4px 0; color:#64748b; font-size:13px;">Subtotal</td>
    <td style="padding:10px 0 4px 0; color:#0f172a; font-size:13px; font-weight:600; text-align:right;">$%.2f</td>
  </tr>
  <tr>
    <td style="padding:4px 0; color:#059669; font-size:13px;">Discount</td>
    <td style="padding:4px 0; color:#059669; font-size:13px; font-weight:600; text-align:right;">-$%.2f</td>
  </tr>
  <tr>
    <td style="padding:8px 0 0 0; border-top:2px solid #0f172a; color:#0f172a; font-size:14px; font-weight:700;">Total</td>
    <td style="padding:8px 0 0 0; border-top:2px solid #0f172a; color:#0f172a; font-size:15px; font-weight:700; text-align:right;">$%.2f</td>
  </tr>
</table>`,
		template.HTMLEscapeString(customerName),
		template.HTMLEscapeString(parties.Code),
		template.HTMLEscapeString(parties.ShopName),
		template.HTMLEscapeString(parties.Code),
		template.HTMLEscapeString(parties.ShopName),
		template.HTMLEscapeString(inv.Code),
		itemRows, subtotalVal, discountVal, totalVal,
	))

	html, err := email.Render(email.TemplateData{
		Title:        "Invoice Finalized",
		Subtitle:     fmt.Sprintf("Booking %s at %s", parties.Code, parties.ShopName),
		Body:         body,
		InfoNote:     template.HTML("Repair work can now begin."),
		CTALabel:     "View Booking",
		CTAURL:       fmt.Sprintf("%s/customer/bookings/%s", s.srv.FrontendURL, inv.BookingID),
		AssetBaseURL: s.srv.FrontendURL,
	})
	if err != nil {
		s.logger.Error("failed to render invoice finalized email", zap.Error(err))
		return
	}

	if err := s.mailer.SendThreaded([]string{customerEmail}, fmt.Sprintf("Invoice Finalized: %s", parties.Code), html, "booking-"+inv.BookingID.String()); err != nil {
		s.logger.Error("failed to send invoice finalized email",
			zap.String("booking_id", inv.BookingID.String()),
			zap.String("customer_email", customerEmail),
			zap.Error(err),
		)
	}
}

// sendTechnicianInvoiceFinalizedEmail tells every assigned technician with a
// verified email that the price is locked in and repair work can start —
// technicians without a verified email are silently skipped.
func (s *service) sendTechnicianInvoiceFinalizedEmail(parties NotifyParties, inv *Invoice) {
	if len(parties.TechnicianUserIDs) == 0 {
		return
	}
	emails, err := s.repo.GetVerifiedTechnicianEmails(context.Background(), parties.TechnicianUserIDs)
	if err != nil {
		s.logger.Error("failed to fetch verified technician emails for invoice finalized notification",
			zap.String("booking_id", inv.BookingID.String()),
			zap.Error(err),
		)
		return
	}
	if len(emails) == 0 {
		return
	}

	body := template.HTML(fmt.Sprintf(`
<p style="margin:0 0 16px 0; color:#334155; font-size:15px; line-height:1.6;">Hello,</p>
<p style="margin:0 0 20px 0; color:#334155; font-size:15px; line-height:1.6;">
  The invoice for booking <strong>%s</strong> at <strong>%s</strong> has been finalized. You can now begin repair work.
</p>`,
		template.HTMLEscapeString(parties.Code),
		template.HTMLEscapeString(parties.ShopName),
	))

	html, err := email.Render(email.TemplateData{
		Title:        "Invoice Finalized",
		Subtitle:     fmt.Sprintf("Booking %s at %s", parties.Code, parties.ShopName),
		Body:         body,
		CTALabel:     "View Task",
		CTAURL:       fmt.Sprintf("%s/technician/tasks/%s", s.srv.FrontendURL, inv.BookingID),
		AssetBaseURL: s.srv.FrontendURL,
	})
	if err != nil {
		s.logger.Error("failed to render technician invoice finalized email", zap.Error(err))
		return
	}

	if err := s.mailer.SendThreaded(emails, fmt.Sprintf("Invoice Finalized: %s", parties.Code), html, "booking-"+inv.BookingID.String()); err != nil {
		s.logger.Error("failed to send technician invoice finalized email",
			zap.String("booking_id", inv.BookingID.String()),
			zap.Error(err),
		)
	}
}
