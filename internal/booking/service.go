package booking

import (
	"context"
	"fmt"
	"html/template"
	"strconv"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/ChanreachTry/mending-backend/internal/config"
	"github.com/ChanreachTry/mending-backend/internal/email"
	"github.com/ChanreachTry/mending-backend/internal/notification"
	"github.com/ChanreachTry/mending-backend/internal/validation"
)

type Service interface {
	// Customer operations
	GetAvailableSlots(ctx context.Context, shopID uuid.UUID, date time.Time, durationMins int, excludeBookingID uuid.UUID, minLeadMinutes int, localNowMinutes int, slotIntervalMins int) ([]time.Time, error)
	PrecheckCreateBooking(ctx context.Context, input CreateBookingInput) (CreateBookingInput, error)
	CreateBooking(ctx context.Context, input CreateBookingInput) (*BookingDetail, error)
	ListMyBookings(ctx context.Context, customerID uuid.UUID, f BookingFilter) ([]BookingInfo, int64, error)
	GetMyBooking(ctx context.Context, customerID, bookingID uuid.UUID) (*BookingDetail, error)
	GetMyBookingRepairReport(ctx context.Context, customerID, bookingID uuid.UUID) (*BookingRepairReport, error)
	CancelMyBooking(ctx context.Context, customerID, bookingID uuid.UUID, reason string) error
	RescheduleDirectly(ctx context.Context, customerID, bookingID uuid.UUID, newTime time.Time) error
	CreateCustomerRescheduleRequest(ctx context.Context, customerID, bookingID uuid.UUID, proposedTime time.Time, reason string) (*RescheduleInfo, error)

	// Technician operations
	GetTechnicianShopServiceMode(ctx context.Context, technicianUserID uuid.UUID) (string, error)
	ListTechnicianTasks(ctx context.Context, technicianUserID uuid.UUID) ([]TechnicianTaskInfo, error)
	GetTechnicianTask(ctx context.Context, taskID, technicianUserID uuid.UUID) (*TechnicianTaskDetail, error)
	AdvanceTechnicianTaskStatus(ctx context.Context, taskID, technicianUserID uuid.UUID, newStatus BookingStatus) error

	// Shop owner operations
	ListShopBookings(ctx context.Context, ownerID uuid.UUID, f BookingFilter) ([]BookingInfo, int64, error)
	GetShopBooking(ctx context.Context, ownerID, bookingID uuid.UUID) (*BookingDetail, error)
	GetShopBookingRepairReport(ctx context.Context, ownerID, bookingID uuid.UUID) (*BookingRepairReport, error)
	ConfirmBooking(ctx context.Context, ownerID, bookingID uuid.UUID) error
	RejectBooking(ctx context.Context, ownerID, bookingID uuid.UUID, reason string) error
	CancelShopBooking(ctx context.Context, ownerID, bookingID uuid.UUID, reason string) error
	AssignTechnician(ctx context.Context, ownerID, bookingID uuid.UUID, technicianIDs []uuid.UUID) (*BookingDetail, error)
	CreateOwnerRescheduleRequest(ctx context.Context, ownerID, bookingID uuid.UUID, proposedTime time.Time, reason string) (*RescheduleInfo, error)

	// Shared
	RespondRescheduleRequest(ctx context.Context, responderID, requestID uuid.UUID, approve bool, rejectionReason string) error
}

// minBookingLeadTime is the minimum time between now and a booking's
// scheduled_time, enforced both at creation and when listing available slots.
const minBookingLeadTime = 15 * time.Minute

// allowOvertimeBookings is a business rule for the whole app, not deployment
// configuration: when true, a booking may be offered/accepted starting any
// time before a technician's schedule ends, even if the service's duration
// would run past that end time — only the start needs to fit. When false,
// a slot must fully fit within the technician's scheduled hours. Change this
// constant directly if the business rule changes; it's not meant to vary
// per environment or per shop.
const allowOvertimeBookings = true

// checkEstimatedDurationConflicts is a business rule for the whole app: when
// true, a candidate booking's estimated total service duration is treated as
// reserved time, so it conflicts with any other booking whose own window
// overlaps that full span. When false, the estimated duration is not
// enforced against other bookings at all — a slot only conflicts if its
// start instant falls inside another booking's already-reserved window,
// leaving it to the shop owner to judge whether two jobs' real durations
// will actually collide. Currently false: durations are estimates only, and
// the owner should decide, not the system. Change this constant directly if
// the business rule changes.
const checkEstimatedDurationConflicts = false

// shopLocalTime is the single timezone the whole app currently assumes for
// every shop — mirrors internal/db/db.go's connection-level
// RuntimeParams["timezone"] = "Asia/Bangkok" (Cambodia's offset, no DST),
// which is what makes CheckShopSlotAvailable/CheckTechnicianAvailable's
// ::time casts correct. GetAvailableSlots does its own Go-side arithmetic
// instead of going through Postgres, so it must use this same offset
// explicitly or its slot times silently drift out of sync with the DB
// checks. A fixed offset (not time.LoadLocation) is used so this doesn't
// depend on the host having IANA tzdata installed. If the app ever supports
// shops outside Cambodia, this is the one place (plus db.go) to generalize
// into a per-shop timezone.
var shopLocalTime = time.FixedZone("+07:00", 7*60*60)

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

// resolveApprovedShop returns the shopID for an owner, erroring if not found or not approved.
func (s *service) resolveApprovedShop(ctx context.Context, ownerID uuid.UUID) (uuid.UUID, error) {
	shopID, status, hasShop, err := s.repo.GetOwnerShopID(ctx, ownerID)
	if err != nil {
		return uuid.Nil, err
	}
	if !hasShop {
		return uuid.Nil, ErrShopNotFound
	}
	if status != "approved" {
		return uuid.Nil, ErrShopNotApproved
	}
	return shopID, nil
}

// recipientBookingURL returns the right dashboard deep link for a booking
// notification recipient, based on whether they're the customer or the
// shop owner for that booking.
func (s *service) recipientBookingURL(detail *BookingDetail, recipientUserID uuid.UUID) string {
	if recipientUserID == detail.CustomerID {
		return fmt.Sprintf("%s/customer/bookings/%s", s.srv.FrontendURL, detail.ID)
	}
	return fmt.Sprintf("%s/shop-owner/bookings/%s", s.srv.FrontendURL, detail.ID)
}

// notify persists the notification (so it shows up in the notifications
// page / unread count on next fetch) and pushes it live over SSE to any
// currently-connected client. Persistence runs synchronously so a failure
// is logged and doesn't get lost; the live push stays fire-and-forget since
// missing it just means the recipient sees it on their next page load
// instead of instantly.
// notifyLive pushes a live SSE event without persisting — only for callers
// that already persisted the notification themselves inside the same DB
// transaction as the triggering action (e.g. CreateBooking), so it isn't
// double-inserted here.
func (s *service) notifyLive(userID uuid.UUID, event notification.Event) {
	go s.hub.Publish(userID, event)
}

func (s *service) notify(userID uuid.UUID, event notification.Event) {
	if err := s.repo.CreateNotification(context.Background(), userID, event.Role, event.Type, event.Title, event.Body, event.Metadata); err != nil {
		s.logger.Error("failed to persist notification",
			zap.String("user_id", userID.String()),
			zap.String("type", event.Type),
			zap.Error(err),
		)
	}
	go s.hub.Publish(userID, event)
}

// ---- Customer operations ----

func (s *service) GetAvailableSlots(ctx context.Context, shopID uuid.UUID, date time.Time, durationMins int, excludeBookingID uuid.UUID, minLeadMinutes int, localNowMinutes int, slotIntervalMins int) ([]time.Time, error) {
	return s.repo.GetAvailableSlots(ctx, shopID, date, durationMins, excludeBookingID, minLeadMinutes, localNowMinutes, slotIntervalMins)
}

func (s *service) PrecheckCreateBooking(ctx context.Context, input CreateBookingInput) (CreateBookingInput, error) {
	return s.validateCreateBooking(ctx, input, true)
}

// validateCreateBooking runs every create-booking validation. checkLeadTime
// controls whether the scheduled_time-vs-now lead time check runs: the
// handler's first call (before uploading issue images to object storage)
// always passes true, but CreateBooking's internal re-validation (which runs
// *after* that upload, which can take real time on a slow connection) passes
// false — otherwise a submission that was comfortably within the 15-minute
// lead when the customer hit submit could get rejected purely because the
// object-storage upload ate into the buffer, not because the customer was
// actually late.
func (s *service) validateCreateBooking(ctx context.Context, input CreateBookingInput, checkLeadTime bool) (CreateBookingInput, error) {
	if _, err := validation.ValidateBookingType(string(input.Type)); err != nil {
		return input, err
	}
	if checkLeadTime {
		if err := validation.ValidateFutureTime(input.ScheduledTime, "scheduled_time", minBookingLeadTime, "15 minutes"); err != nil {
			return input, err
		}
	}
	validatedServices, err := validation.ValidateBookingServices(input.Services)
	if err != nil {
		return input, err
	}
	input.Services = validatedServices
	normalizedAddress, err := validation.ValidateOnSiteAddress(string(input.Type), input.AddressLine, input.Latitude, input.Longitude)
	if err != nil {
		return input, err
	}
	input.AddressLine = normalizedAddress
	normalizedPhone, err := validation.ValidatePhoneNumber(input.PhoneNumber)
	if err != nil {
		return input, err
	}
	input.PhoneNumber = normalizedPhone
	normalizedNote, err := validation.ValidateBookingDescription(input.CustomerNote)
	if err != nil {
		return input, err
	}
	input.CustomerNote = normalizedNote
	totalQuantity := validation.TotalServiceQuantity(input.Services)
	if err := validation.ValidateBookingImageCount(len(input.ImageURLs), totalQuantity); err != nil {
		return input, err
	}

	ownerID, shopStatus, err := s.repo.GetShopOwnerAndStatus(ctx, input.ShopID)
	if err != nil {
		return input, err
	}
	if shopStatus != "approved" {
		return input, ErrShopNotApproved
	}
	if ownerID == input.CustomerID {
		return input, ErrCannotBookOwnShop
	}

	hasTechnician, err := s.repo.ShopHasActiveTechnician(ctx, input.ShopID)
	if err != nil {
		return input, fmt.Errorf("check shop technicians: %w", err)
	}
	if !hasTechnician {
		return input, ErrShopHasNoTechnicians
	}

	// Collect unique service IDs for DB fetch.
	svcIDSet := make(map[uuid.UUID]bool)
	for _, si := range input.Services {
		svcIDSet[si.ServiceID] = true
	}
	svcIDs := make([]uuid.UUID, 0, len(svcIDSet))
	for id := range svcIDSet {
		svcIDs = append(svcIDs, id)
	}

	services, err := s.repo.GetServicesForShop(ctx, input.ShopID, svcIDs)
	if err != nil {
		return input, fmt.Errorf("fetch services: %w", err)
	}
	if len(services) != len(svcIDs) {
		return input, ErrServiceNotFound
	}

	svcByID := make(map[uuid.UUID]shopService, len(services))
	for _, svc := range services {
		svcByID[svc.id] = svc
	}
	for _, si := range input.Services {
		mode := svcByID[si.ServiceID].serviceMode
		if mode != "both" && mode != string(input.Type) {
			return input, &validation.ValidationError{
				Message: fmt.Sprintf("service %q is not available for %s bookings", svcByID[si.ServiceID].name, input.Type),
			}
		}
	}

	if err := s.repo.CheckCreateBookingAllowed(ctx, input); err != nil {
		return input, err
	}

	return input, nil
}

func (s *service) CreateBooking(ctx context.Context, input CreateBookingInput) (*BookingDetail, error) {
	input, err := s.validateCreateBooking(ctx, input, false)
	if err != nil {
		return nil, err
	}

	svcIDSet := make(map[uuid.UUID]bool)
	for _, si := range input.Services {
		svcIDSet[si.ServiceID] = true
	}
	svcIDs := make([]uuid.UUID, 0, len(svcIDSet))
	for id := range svcIDSet {
		svcIDs = append(svcIDs, id)
	}

	services, err := s.repo.GetServicesForShop(ctx, input.ShopID, svcIDs)
	if err != nil {
		return nil, fmt.Errorf("fetch services: %w", err)
	}

	detail, ownerUserID, err := s.repo.CreateBooking(ctx, input, services)
	if err != nil {
		return nil, err
	}

	// Already persisted transactionally inside repo.CreateBooking, so only
	// the live push is needed here — notify() would double-insert it.
	s.notifyLive(ownerUserID, notification.Event{
		ID:    detail.ID.String(),
		Role:  "shop_owner",
		Type:  "booking_created",
		Title: "New Booking Request",
		Body:  fmt.Sprintf("A new booking (%s) has been requested.", detail.Code),
		Metadata: []byte(fmt.Sprintf(`{"booking_id":%q,"booking_code":%q}`,
			detail.ID, detail.Code)),
	})

	go s.sendBookingCreatedEmail(detail, input.ShopID)

	return detail, nil
}

func (s *service) sendBookingCreatedEmail(detail *BookingDetail, shopID uuid.UUID) {
	ownerEmail, ownerName, err := s.repo.GetOwnerEmailByShopID(context.Background(), shopID)
	if err != nil {
		s.logger.Error("failed to fetch owner email for booking notification",
			zap.String("shop_id", shopID.String()),
			zap.Error(err),
		)
		return
	}

	scheduledLocal := detail.ScheduledTime.In(time.FixedZone("ICT", 7*60*60))
	scheduledStr := scheduledLocal.Format("02 Jan 2006, 3:04 PM (UTC+7)")

	bookingTypeLabel := "In-Store"
	if detail.Type == TypeOnSite {
		bookingTypeLabel = "On-Site"
	}

	serviceRows := ""
	for _, svc := range detail.Services {
		serviceRows += fmt.Sprintf(`
      <tr>
        <td style="padding:10px 0; border-bottom:1px solid #e2e8f0; vertical-align:top;">
          <span style="display:block; color:#0f172a; font-size:14px; font-weight:600;">%s</span>
          <span style="display:block; color:#64748b; font-size:12px; margin-top:2px;">Qty %d &times; %s</span>
        </td>
        <td style="padding:10px 0; border-bottom:1px solid #e2e8f0; color:#0f172a; font-size:14px; font-weight:600; text-align:right; vertical-align:top;">%s</td>
      </tr>`,
			template.HTMLEscapeString(svc.ServiceName), svc.Quantity, formatBookingServicePrice(svc), formatBookingServiceSubtotal(svc))
	}

	body := template.HTML(fmt.Sprintf(`
<p style="margin:0 0 16px 0; color:#334155; font-size:15px; line-height:1.6;">Hello %s,</p>
<p style="margin:0 0 20px 0; color:#334155; font-size:15px; line-height:1.6;">
  A new booking request has come in for <strong>%s</strong>. Here's a quick summary:
</p>

<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background-color:#f8fafc; border-radius:14px; margin-bottom:24px;">
  <tr><td style="padding:18px 20px;">
    <table role="presentation" width="100%%" cellpadding="0" cellspacing="0">
      <tr><td style="padding:4px 0; color:#64748b; font-size:13px;">Booking Code</td><td style="padding:4px 0; color:#0f172a; font-size:13px; font-weight:600; text-align:right;">%s</td></tr>
      <tr><td style="padding:4px 0; color:#64748b; font-size:13px;">Customer</td><td style="padding:4px 0; color:#0f172a; font-size:13px; font-weight:600; text-align:right;">%s</td></tr>
      <tr><td style="padding:4px 0; color:#64748b; font-size:13px;">Type</td><td style="padding:4px 0; color:#0f172a; font-size:13px; font-weight:600; text-align:right;">%s</td></tr>
      <tr><td style="padding:4px 0; color:#64748b; font-size:13px;">Scheduled</td><td style="padding:4px 0; color:#0f172a; font-size:13px; font-weight:600; text-align:right;">%s</td></tr>
    </table>
  </td></tr>
</table>

<p style="margin:0 0 8px 0; color:#64748b; font-size:12px; font-weight:700; text-transform:uppercase; letter-spacing:0.08em;">Services Requested</p>
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0">
  %s
  <tr>
    <td style="padding:14px 0 0 0; color:#0f172a; font-size:14px; font-weight:700;">Estimated Total</td>
    <td style="padding:14px 0 0 0; color:#0f172a; font-size:15px; font-weight:700; text-align:right;">%s</td>
  </tr>
</table>`,
		ownerName,
		detail.ShopName,
		detail.Code,
		detail.CustomerName,
		bookingTypeLabel,
		scheduledStr,
		serviceRows,
		formatBookingEstimatedTotal(detail.Services),
	))

	infoNote := template.HTML("This booking is currently <strong>pending</strong>. Confirm or reject it from your dashboard. The customer is waiting to hear back.")
	bookingURL := fmt.Sprintf("%s/shop-owner/bookings/%s", s.srv.FrontendURL, detail.ID)

	html, err := email.Render(email.TemplateData{
		Title:        "New Booking Request",
		Subtitle:     fmt.Sprintf("Booking %s at %s", detail.Code, detail.ShopName),
		Body:         body,
		InfoNote:     infoNote,
		CTALabel:     "Review Booking",
		CTAURL:       bookingURL,
		AssetBaseURL: s.srv.FrontendURL,
	})
	if err != nil {
		s.logger.Error("failed to render booking created email", zap.Error(err))
		return
	}

	if err := s.mailer.SendThreaded([]string{ownerEmail}, fmt.Sprintf("New Booking Request: %s", detail.Code), html, bookingThreadKey(detail.ID)); err != nil {
		s.logger.Error("failed to send booking created email",
			zap.String("booking_id", detail.ID.String()),
			zap.String("owner_email", ownerEmail),
			zap.Error(err),
		)
	}
}

// bookingThreadKey returns the shared email thread key for every
// notification about one booking (new request, confirmed, technician
// updates, invoice finalized, completed, etc.), so mail clients group them
// into a single conversation regardless of which service sends them.
func bookingThreadKey(bookingID uuid.UUID) string {
	return "booking-" + bookingID.String()
}

// sendBookingActionEmail fetches recipientUserID's email and renders+sends
// the shared branded layout, logging and bailing out on any failure (these
// always run from a goroutine after the triggering action already
// succeeded, so a delivery failure here must never bubble up as an API error).
func (s *service) sendBookingActionEmail(bookingID, recipientUserID uuid.UUID, subject, title, subtitle string, body, infoNote template.HTML, ctaLabel, ctaURL string) {
	recipientEmail, _, err := s.repo.GetUserEmail(context.Background(), recipientUserID)
	if err != nil || recipientEmail == "" {
		s.logger.Error("failed to fetch recipient email for booking notification",
			zap.String("booking_id", bookingID.String()),
			zap.Error(err),
		)
		return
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
		s.logger.Error("failed to render booking notification email", zap.Error(err))
		return
	}

	if err := s.mailer.SendThreaded([]string{recipientEmail}, subject, html, bookingThreadKey(bookingID)); err != nil {
		s.logger.Error("failed to send booking notification email",
			zap.String("booking_id", bookingID.String()),
			zap.String("recipient_email", recipientEmail),
			zap.Error(err),
		)
	}
}

func formatBookingScheduledTime(t time.Time) string {
	return t.In(time.FixedZone("ICT", 7*60*60)).Format("02 Jan 2006, 3:04 PM (UTC+7)")
}

func technicianTasksURL(base string) string {
	return base + "/technician/tasks"
}

func technicianTaskURL(base string, bookingID uuid.UUID) string {
	return fmt.Sprintf("%s/technician/tasks/%s", base, bookingID)
}

// sendTechnicianEmails renders the shared branded layout once and sends it
// to every technician in technicianUserIDs who has a verified email on
// file — unlike customer/owner emails (always sent to whatever address is
// on the account), technicians without a verified email are silently
// skipped, and a booking with no verified-email technicians sends nothing.
func (s *service) sendTechnicianEmails(bookingID uuid.UUID, technicianUserIDs []uuid.UUID, subject, title, subtitle string, body, infoNote template.HTML, ctaLabel, ctaURL string) {
	if len(technicianUserIDs) == 0 {
		return
	}
	emails, err := s.repo.GetVerifiedTechnicianEmails(context.Background(), technicianUserIDs)
	if err != nil {
		s.logger.Error("failed to fetch verified technician emails",
			zap.String("booking_id", bookingID.String()),
			zap.Error(err),
		)
		return
	}
	if len(emails) == 0 {
		return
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
		s.logger.Error("failed to render technician notification email", zap.Error(err))
		return
	}

	if err := s.mailer.SendThreaded(emails, subject, html, bookingThreadKey(bookingID)); err != nil {
		s.logger.Error("failed to send technician notification email",
			zap.String("booking_id", bookingID.String()),
			zap.Error(err),
		)
	}
}

func (s *service) sendTechnicianAssignedEmail(detail *BookingDetail, technicianUserIDs []uuid.UUID) {
	body := template.HTML(fmt.Sprintf(`
<p style="margin:0 0 16px 0; color:#334155; font-size:15px; line-height:1.6;">Hello,</p>
<p style="margin:0 0 20px 0; color:#334155; font-size:15px; line-height:1.6;">
  You've been assigned to booking <strong>%s</strong> at <strong>%s</strong>, scheduled for <strong>%s</strong>.
</p>`,
		template.HTMLEscapeString(detail.Code),
		template.HTMLEscapeString(detail.ShopName),
		formatBookingScheduledTime(detail.ScheduledTime),
	))

	s.sendTechnicianEmails(detail.ID, technicianUserIDs,
		fmt.Sprintf("New Task Assigned: %s", detail.Code),
		"New Task Assigned",
		fmt.Sprintf("Booking %s at %s", detail.Code, detail.ShopName),
		body,
		template.HTML(""),
		"View Task",
		technicianTaskURL(s.srv.FrontendURL, detail.ID),
	)
}

func (s *service) sendTechnicianUnassignedEmail(detail *BookingDetail, technicianUserIDs []uuid.UUID) {
	body := template.HTML(fmt.Sprintf(`
<p style="margin:0 0 16px 0; color:#334155; font-size:15px; line-height:1.6;">Hello,</p>
<p style="margin:0 0 20px 0; color:#334155; font-size:15px; line-height:1.6;">
  You're no longer assigned to booking <strong>%s</strong> at <strong>%s</strong>.
</p>`,
		template.HTMLEscapeString(detail.Code),
		template.HTMLEscapeString(detail.ShopName),
	))

	s.sendTechnicianEmails(detail.ID, technicianUserIDs,
		fmt.Sprintf("Task Reassigned: %s", detail.Code),
		"Task Reassigned",
		fmt.Sprintf("Booking %s at %s", detail.Code, detail.ShopName),
		body,
		template.HTML(""),
		"View Your Tasks",
		technicianTasksURL(s.srv.FrontendURL),
	)
}

func (s *service) sendTechnicianRescheduledEmail(detail *BookingDetail, technicianUserIDs []uuid.UUID, newTime time.Time) {
	body := template.HTML(fmt.Sprintf(`
<p style="margin:0 0 16px 0; color:#334155; font-size:15px; line-height:1.6;">Hello,</p>
<p style="margin:0 0 20px 0; color:#334155; font-size:15px; line-height:1.6;">
  Booking <strong>%s</strong> at <strong>%s</strong> has been rescheduled to <strong>%s</strong>.
</p>`,
		template.HTMLEscapeString(detail.Code),
		template.HTMLEscapeString(detail.ShopName),
		formatBookingScheduledTime(newTime),
	))

	s.sendTechnicianEmails(detail.ID, technicianUserIDs,
		fmt.Sprintf("Booking Rescheduled: %s", detail.Code),
		"Booking Rescheduled",
		fmt.Sprintf("Booking %s at %s", detail.Code, detail.ShopName),
		body,
		template.HTML(""),
		"View Task",
		technicianTaskURL(s.srv.FrontendURL, detail.ID),
	)
}

func (s *service) sendTechnicianCancelledEmail(detail *BookingDetail, technicianUserIDs []uuid.UUID, cancelledByLabel, reason string) {
	body := template.HTML(fmt.Sprintf(`
<p style="margin:0 0 16px 0; color:#334155; font-size:15px; line-height:1.6;">Hello,</p>
<p style="margin:0 0 20px 0; color:#334155; font-size:15px; line-height:1.6;">
  Booking <strong>%s</strong> at <strong>%s</strong> has been cancelled by %s. You're no longer needed for this job.
</p>`,
		template.HTMLEscapeString(detail.Code),
		template.HTMLEscapeString(detail.ShopName),
		cancelledByLabel,
	))

	infoNote := template.HTML("")
	if reason != "" {
		infoNote = template.HTML(fmt.Sprintf(`<strong>Reason:</strong> %s`, template.HTMLEscapeString(reason)))
	}

	s.sendTechnicianEmails(detail.ID, technicianUserIDs,
		fmt.Sprintf("Booking Cancelled: %s", detail.Code),
		"Booking Cancelled",
		fmt.Sprintf("Booking %s at %s", detail.Code, detail.ShopName),
		body,
		infoNote,
		"View Your Tasks",
		technicianTasksURL(s.srv.FrontendURL),
	)
}

func (s *service) sendBookingConfirmedEmail(detail *BookingDetail, customerID uuid.UUID) {
	_, customerName, err := s.repo.GetUserEmail(context.Background(), customerID)
	if err != nil {
		customerName = "there"
	}

	body := template.HTML(fmt.Sprintf(`
<p style="margin:0 0 16px 0; color:#334155; font-size:15px; line-height:1.6;">Hello %s,</p>
<p style="margin:0 0 20px 0; color:#334155; font-size:15px; line-height:1.6;">
  Good news! <strong>%s</strong> has confirmed your booking. Here's a quick summary:
</p>

<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background-color:#f8fafc; border-radius:14px;">
  <tr><td style="padding:18px 20px;">
    <table role="presentation" width="100%%" cellpadding="0" cellspacing="0">
      <tr><td style="padding:4px 0; color:#64748b; font-size:13px;">Booking Code</td><td style="padding:4px 0; color:#0f172a; font-size:13px; font-weight:600; text-align:right;">%s</td></tr>
      <tr><td style="padding:4px 0; color:#64748b; font-size:13px;">Shop</td><td style="padding:4px 0; color:#0f172a; font-size:13px; font-weight:600; text-align:right;">%s</td></tr>
      <tr><td style="padding:4px 0; color:#64748b; font-size:13px;">Scheduled</td><td style="padding:4px 0; color:#0f172a; font-size:13px; font-weight:600; text-align:right;">%s</td></tr>
    </table>
  </td></tr>
</table>`,
		template.HTMLEscapeString(customerName),
		template.HTMLEscapeString(detail.ShopName),
		template.HTMLEscapeString(detail.Code),
		template.HTMLEscapeString(detail.ShopName),
		formatBookingScheduledTime(detail.ScheduledTime),
	))

	s.sendBookingActionEmail(detail.ID, customerID,
		fmt.Sprintf("Booking Confirmed: %s", detail.Code),
		"Booking Confirmed",
		fmt.Sprintf("Booking %s at %s", detail.Code, detail.ShopName),
		body,
		template.HTML("The shop will assign a technician shortly. You'll be notified as your booking progresses."),
		"View Booking",
		fmt.Sprintf("%s/customer/bookings/%s", s.srv.FrontendURL, detail.ID),
	)
}

func (s *service) sendBookingRejectedEmail(detail *BookingDetail, customerID uuid.UUID, reason string) {
	_, customerName, err := s.repo.GetUserEmail(context.Background(), customerID)
	if err != nil {
		customerName = "there"
	}

	body := template.HTML(fmt.Sprintf(`
<p style="margin:0 0 16px 0; color:#334155; font-size:15px; line-height:1.6;">Hello %s,</p>
<p style="margin:0 0 20px 0; color:#334155; font-size:15px; line-height:1.6;">
  Unfortunately, <strong>%s</strong> was not able to accept your booking request <strong>%s</strong>.
</p>`,
		template.HTMLEscapeString(customerName),
		template.HTMLEscapeString(detail.ShopName),
		template.HTMLEscapeString(detail.Code),
	))

	s.sendBookingActionEmail(detail.ID, customerID,
		fmt.Sprintf("Booking Not Accepted: %s", detail.Code),
		"Booking Not Accepted",
		fmt.Sprintf("Booking %s at %s", detail.Code, detail.ShopName),
		body,
		template.HTML(fmt.Sprintf(`<strong>Reason:</strong> %s`, template.HTMLEscapeString(reason))),
		"Find Another Shop",
		fmt.Sprintf("%s/customer/booking-history", s.srv.FrontendURL),
	)
}

// sendBookingCancelledEmail notifies whichever party didn't cancel the
// booking. cancelledByLabel is "the shop" or "the customer", and
// recipientURL/recipientLabel point the CTA at the right dashboard.
func (s *service) sendBookingCancelledEmail(detail *BookingDetail, recipientUserID uuid.UUID, cancelledByLabel, reason, recipientURL string) {
	body := template.HTML(fmt.Sprintf(`
<p style="margin:0 0 16px 0; color:#334155; font-size:15px; line-height:1.6;">Hello,</p>
<p style="margin:0 0 20px 0; color:#334155; font-size:15px; line-height:1.6;">
  Booking <strong>%s</strong> at <strong>%s</strong> has been cancelled by %s.
</p>`,
		template.HTMLEscapeString(detail.Code),
		template.HTMLEscapeString(detail.ShopName),
		cancelledByLabel,
	))

	infoNote := template.HTML("")
	if reason != "" {
		infoNote = template.HTML(fmt.Sprintf(`<strong>Reason:</strong> %s`, template.HTMLEscapeString(reason)))
	}

	s.sendBookingActionEmail(detail.ID, recipientUserID,
		fmt.Sprintf("Booking Cancelled: %s", detail.Code),
		"Booking Cancelled",
		fmt.Sprintf("Booking %s at %s", detail.Code, detail.ShopName),
		body,
		infoNote,
		"View Details",
		recipientURL,
	)
}

// sendBookingRescheduledEmail notifies a recipient that a booking's time
// has already changed (instant customer reschedule of a pending booking,
// or a formal reschedule request that was just approved).
func (s *service) sendBookingRescheduledEmail(detail *BookingDetail, recipientUserID uuid.UUID, newTime time.Time, recipientURL string) {
	body := template.HTML(fmt.Sprintf(`
<p style="margin:0 0 16px 0; color:#334155; font-size:15px; line-height:1.6;">Hello,</p>
<p style="margin:0 0 20px 0; color:#334155; font-size:15px; line-height:1.6;">
  Booking <strong>%s</strong> at <strong>%s</strong> has been rescheduled to <strong>%s</strong>.
</p>`,
		template.HTMLEscapeString(detail.Code),
		template.HTMLEscapeString(detail.ShopName),
		formatBookingScheduledTime(newTime),
	))

	s.sendBookingActionEmail(detail.ID, recipientUserID,
		fmt.Sprintf("Booking Rescheduled: %s", detail.Code),
		"Booking Rescheduled",
		fmt.Sprintf("Booking %s at %s", detail.Code, detail.ShopName),
		body,
		template.HTML(""),
		"View Booking",
		recipientURL,
	)
}

// sendRescheduleRequestedEmail notifies the responder that the other party
// proposed a new time and is waiting for their approval.
func (s *service) sendRescheduleRequestedEmail(detail *BookingDetail, recipientUserID uuid.UUID, requestedByLabel string, proposedTime time.Time, reason, recipientURL string) {
	body := template.HTML(fmt.Sprintf(`
<p style="margin:0 0 16px 0; color:#334155; font-size:15px; line-height:1.6;">Hello,</p>
<p style="margin:0 0 20px 0; color:#334155; font-size:15px; line-height:1.6;">
  %s has proposed rescheduling booking <strong>%s</strong> at <strong>%s</strong> to <strong>%s</strong>. Please review and respond.
</p>`,
		requestedByLabel,
		template.HTMLEscapeString(detail.Code),
		template.HTMLEscapeString(detail.ShopName),
		formatBookingScheduledTime(proposedTime),
	))

	infoNote := template.HTML("")
	if reason != "" {
		infoNote = template.HTML(fmt.Sprintf(`<strong>Reason:</strong> %s`, template.HTMLEscapeString(reason)))
	}

	s.sendBookingActionEmail(detail.ID, recipientUserID,
		fmt.Sprintf("Reschedule Requested: %s", detail.Code),
		"Reschedule Requested",
		fmt.Sprintf("Booking %s at %s", detail.Code, detail.ShopName),
		body,
		infoNote,
		"Review Request",
		recipientURL,
	)
}

// sendRescheduleDeclinedEmail notifies the original requester that their
// proposed time was not accepted.
func (s *service) sendRescheduleDeclinedEmail(detail *BookingDetail, recipientUserID uuid.UUID, reason, recipientURL string) {
	body := template.HTML(fmt.Sprintf(`
<p style="margin:0 0 16px 0; color:#334155; font-size:15px; line-height:1.6;">Hello,</p>
<p style="margin:0 0 20px 0; color:#334155; font-size:15px; line-height:1.6;">
  Your reschedule request for booking <strong>%s</strong> at <strong>%s</strong> was not accepted. The original scheduled time stays in place.
</p>`,
		template.HTMLEscapeString(detail.Code),
		template.HTMLEscapeString(detail.ShopName),
	))

	infoNote := template.HTML("")
	if reason != "" {
		infoNote = template.HTML(fmt.Sprintf(`<strong>Reason:</strong> %s`, template.HTMLEscapeString(reason)))
	}

	s.sendBookingActionEmail(detail.ID, recipientUserID,
		fmt.Sprintf("Reschedule Not Accepted: %s", detail.Code),
		"Reschedule Not Accepted",
		fmt.Sprintf("Booking %s at %s", detail.Code, detail.ShopName),
		body,
		infoNote,
		"View Booking",
		recipientURL,
	)
}

// formatBookingServicePrice renders one service line's unit price for the
// booking-created email (mirrors the frontend's review-page price label).
func formatBookingServicePrice(svc ServiceDetail) string {
	minPrice, _ := strconv.ParseFloat(svc.MinPrice, 64)
	if svc.PricingMode == "range" && svc.MaxPrice != nil {
		if maxPrice, err := strconv.ParseFloat(*svc.MaxPrice, 64); err == nil && maxPrice > minPrice {
			return fmt.Sprintf("$%.2f - $%.2f", minPrice, maxPrice)
		}
	}
	if minPrice == 0 {
		return "Free"
	}
	return fmt.Sprintf("$%.2f", minPrice)
}

func bookingServicePriceRange(svc ServiceDetail) (minPrice, maxPrice float64) {
	minPrice, _ = strconv.ParseFloat(svc.MinPrice, 64)
	maxPrice = minPrice
	if svc.PricingMode == "range" && svc.MaxPrice != nil {
		if mp, err := strconv.ParseFloat(*svc.MaxPrice, 64); err == nil && mp > minPrice {
			maxPrice = mp
		}
	}
	return minPrice, maxPrice
}

func formatBookingServiceSubtotal(svc ServiceDetail) string {
	minPrice, maxPrice := bookingServicePriceRange(svc)
	minSub := minPrice * float64(svc.Quantity)
	maxSub := maxPrice * float64(svc.Quantity)
	if minSub == 0 && maxSub == 0 {
		return "Free"
	}
	if minSub == maxSub {
		return fmt.Sprintf("$%.2f", minSub)
	}
	return fmt.Sprintf("$%.2f - $%.2f", minSub, maxSub)
}

func formatInvoiceEmailSection(inv *emailInvoice) template.HTML {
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

	return template.HTML(fmt.Sprintf(`
<p style="margin:20px 0 8px 0; color:#64748b; font-size:12px; font-weight:700; text-transform:uppercase; letter-spacing:0.08em;">Invoice %s</p>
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
		template.HTMLEscapeString(inv.Code), itemRows, subtotalVal, discountVal, totalVal))
}

func formatBookingEstimatedTotal(services []ServiceDetail) string {
	var totalMin, totalMax float64
	for _, svc := range services {
		minPrice, maxPrice := bookingServicePriceRange(svc)
		totalMin += minPrice * float64(svc.Quantity)
		totalMax += maxPrice * float64(svc.Quantity)
	}
	if totalMin == 0 && totalMax == 0 {
		return "Free"
	}
	if totalMin == totalMax {
		return fmt.Sprintf("$%.2f", totalMin)
	}
	return fmt.Sprintf("$%.2f - $%.2f", totalMin, totalMax)
}

func (s *service) ListMyBookings(ctx context.Context, customerID uuid.UUID, f BookingFilter) ([]BookingInfo, int64, error) {
	return s.repo.ListCustomerBookings(ctx, customerID, f)
}

func (s *service) GetMyBooking(ctx context.Context, customerID, bookingID uuid.UUID) (*BookingDetail, error) {
	return s.repo.GetBookingAsCustomer(ctx, bookingID, customerID)
}

func (s *service) GetMyBookingRepairReport(ctx context.Context, customerID, bookingID uuid.UUID) (*BookingRepairReport, error) {
	return s.repo.GetCustomerRepairReport(ctx, bookingID, customerID)
}

func (s *service) CancelMyBooking(ctx context.Context, customerID, bookingID uuid.UUID, reason string) error {
	reason, err := validation.ValidateOptionalBookingReason(reason)
	if err != nil {
		return err
	}
	ownerUserID, err := s.repo.CancelBookingAsCustomer(ctx, bookingID, customerID, reason)
	if err != nil {
		return err
	}
	s.notify(ownerUserID, notification.Event{
		ID:       bookingID.String(),
		Role:     "shop_owner",
		Type:     "booking_cancelled",
		Title:    "Booking Cancelled",
		Body:     "A customer has cancelled their booking.",
		Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID)),
	})
	techUserIDs, terr := s.repo.GetAssignedTechnicianUserIDs(ctx, bookingID)
	if terr != nil {
		s.logger.Error("failed to fetch technicians for cancellation notification", zap.Error(terr))
	}
	for _, techUserID := range techUserIDs {
		s.notify(techUserID, notification.Event{
			ID:       bookingID.String(),
			Role:     "technician",
			Type:     "booking_cancelled",
			Title:    "Booking Cancelled",
			Body:     "The customer has cancelled this booking.",
			Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID)),
		})
	}
	if detail, derr := s.repo.GetBookingDetailByID(ctx, bookingID); derr == nil {
		ownerURL := fmt.Sprintf("%s/shop-owner/bookings/%s", s.srv.FrontendURL, bookingID)
		go s.sendBookingCancelledEmail(detail, ownerUserID, "the customer", reason, ownerURL)
		go s.sendTechnicianCancelledEmail(detail, techUserIDs, "the customer", reason)
	} else {
		s.logger.Error("failed to fetch booking detail for cancellation email", zap.Error(derr))
	}
	return nil
}

func (s *service) RescheduleDirectly(ctx context.Context, customerID, bookingID uuid.UUID, newTime time.Time) error {
	if err := validation.ValidateFutureTime(newTime, "scheduled_time", minBookingLeadTime, "15 minutes"); err != nil {
		return err
	}
	ownerUserID, err := s.repo.RescheduleDirectly(ctx, bookingID, customerID, newTime)
	if err != nil {
		return err
	}
	s.notify(ownerUserID, notification.Event{
		ID:       bookingID.String(),
		Role:     "shop_owner",
		Type:     "booking_rescheduled",
		Title:    "Booking Rescheduled",
		Body:     fmt.Sprintf("A customer rescheduled their booking to %s.", newTime.Format(time.RFC3339)),
		Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID)),
	})
	if detail, derr := s.repo.GetBookingDetailByID(ctx, bookingID); derr == nil {
		ownerURL := fmt.Sprintf("%s/shop-owner/bookings/%s", s.srv.FrontendURL, bookingID)
		go s.sendBookingRescheduledEmail(detail, ownerUserID, newTime, ownerURL)
	} else {
		s.logger.Error("failed to fetch booking detail for reschedule email", zap.Error(derr))
	}
	return nil
}

func (s *service) CreateCustomerRescheduleRequest(ctx context.Context, customerID, bookingID uuid.UUID, proposedTime time.Time, reason string) (*RescheduleInfo, error) {
	if err := validation.ValidateFutureTime(proposedTime, "proposed_time", minBookingLeadTime, "15 minutes"); err != nil {
		return nil, err
	}
	reason, err := validation.ValidateOptionalBookingReason(reason)
	if err != nil {
		return nil, err
	}
	// Responder is the shop owner — fetch their user ID via the booking's shop.
	detail, err := s.repo.GetBookingAsCustomer(ctx, bookingID, customerID)
	if err != nil {
		return nil, err
	}

	ownerUserID, fetchErr := s.getShopOwnerUserID(ctx, detail.ShopID)
	if fetchErr != nil {
		return nil, fetchErr
	}

	info, err := s.repo.CreateRescheduleRequest(ctx, bookingID, customerID, ownerUserID, proposedTime, reason, false)
	if err != nil {
		return nil, err
	}
	s.notify(ownerUserID, notification.Event{
		ID:    info.ID.String(),
		Role:  "shop_owner",
		Type:  "reschedule_requested",
		Title: "Reschedule Request",
		Body:  fmt.Sprintf("A customer has requested to reschedule booking %s.", detail.Code),
		Metadata: []byte(fmt.Sprintf(`{"reschedule_id":%q,"booking_id":%q}`,
			info.ID, bookingID)),
	})
	ownerURL := fmt.Sprintf("%s/shop-owner/bookings/%s", s.srv.FrontendURL, bookingID)
	go s.sendRescheduleRequestedEmail(detail, ownerUserID, "The customer", proposedTime, reason, ownerURL)
	return info, nil
}

// ---- Technician operations ----

func (s *service) requireActiveTechnician(ctx context.Context, technicianUserID uuid.UUID) error {
	active, err := s.repo.IsTechnicianUserActive(ctx, technicianUserID)
	if err != nil {
		return err
	}
	if !active {
		return ErrTechnicianNotActive
	}
	return nil
}

func (s *service) GetTechnicianShopServiceMode(ctx context.Context, technicianUserID uuid.UUID) (string, error) {
	if err := s.requireActiveTechnician(ctx, technicianUserID); err != nil {
		return "", err
	}
	return s.repo.GetTechnicianShopServiceMode(ctx, technicianUserID)
}

func (s *service) ListTechnicianTasks(ctx context.Context, technicianUserID uuid.UUID) ([]TechnicianTaskInfo, error) {
	if err := s.requireActiveTechnician(ctx, technicianUserID); err != nil {
		return nil, err
	}
	return s.repo.ListTechnicianTasks(ctx, technicianUserID)
}

func (s *service) GetTechnicianTask(ctx context.Context, taskID, technicianUserID uuid.UUID) (*TechnicianTaskDetail, error) {
	if err := s.requireActiveTechnician(ctx, technicianUserID); err != nil {
		return nil, err
	}
	return s.repo.GetTechnicianTask(ctx, taskID, technicianUserID)
}

func (s *service) AdvanceTechnicianTaskStatus(ctx context.Context, taskID, technicianUserID uuid.UUID, newStatus BookingStatus) error {
	if err := s.requireActiveTechnician(ctx, technicianUserID); err != nil {
		return err
	}
	if err := s.repo.AdvanceTechnicianTaskStatus(ctx, taskID, technicianUserID, newStatus); err != nil {
		return err
	}

	detail, derr := s.repo.GetBookingDetailByID(ctx, taskID)
	if derr != nil {
		s.logger.Error("failed to fetch booking detail after status advance", zap.Error(derr))
		return nil
	}
	ownerUserID, oerr := s.getShopOwnerUserID(ctx, detail.ShopID)
	if oerr != nil {
		s.logger.Error("failed to fetch shop owner for status notification", zap.Error(oerr))
		return nil
	}

	// Every transition notifies both parties in-app, even ones with no email.
	eventType := fmt.Sprintf("booking_%s", newStatus)
	customerTitle, customerBody, ownerTitle, ownerBody := technicianStatusNotificationContent(newStatus, detail.Type, detail.Code)
	s.notify(detail.CustomerID, notification.Event{
		ID:       taskID.String(),
		Role:     "customer",
		Type:     eventType,
		Title:    customerTitle,
		Body:     customerBody,
		Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, taskID)),
	})
	s.notify(ownerUserID, notification.Event{
		ID:       taskID.String(),
		Role:     "shop_owner",
		Type:     eventType,
		Title:    ownerTitle,
		Body:     ownerBody,
		Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, taskID)),
	})

	// Also tell any other technician co-assigned to this booking — otherwise
	// their task detail page has no way to know the status changed until
	// they manually refresh.
	if techUserIDs, terr := s.repo.GetAssignedTechnicianUserIDs(ctx, taskID); terr == nil {
		for _, techUserID := range techUserIDs {
			if techUserID == technicianUserID {
				continue
			}
			s.notify(techUserID, notification.Event{
				ID:       taskID.String(),
				Role:     "technician",
				Type:     eventType,
				Title:    ownerTitle,
				Body:     ownerBody,
				Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, taskID)),
			})
		}
	} else {
		s.logger.Error("failed to fetch co-assigned technicians for status notification", zap.Error(terr))
	}

	switch newStatus {
	case StatusOnTheWay:
		go s.sendTechnicianOnTheWayEmail(detail)
	case StatusArrived:
		// In-store "arrived" just means the customer showed up at the shop —
		// they're already there, so there's nothing useful to email them about.
		if detail.Type == TypeOnSite {
			go s.sendTechnicianArrivedEmail(detail)
		}
	case StatusChecking:
		go s.sendCheckingStartedEmail(detail, ownerUserID)
	case StatusCompleted:
		go s.sendBookingCompletedEmail(detail, detail.CustomerID, s.recipientBookingURL(detail, detail.CustomerID))
		go s.sendBookingCompletedEmail(detail, ownerUserID, s.recipientBookingURL(detail, ownerUserID))
	}

	return nil
}

// technicianStatusNotificationContent returns the in-app notification title
// and body for both the customer and shop owner for a technician status
// transition. Every transition notifies both parties, even the ones that
// don't also trigger an email.
func technicianStatusNotificationContent(status BookingStatus, bookingType BookingType, code string) (customerTitle, customerBody, ownerTitle, ownerBody string) {
	switch status {
	case StatusOnTheWay:
		return "Technician On The Way",
			fmt.Sprintf("Your technician is on the way for booking %s.", code),
			"Technician On The Way",
			fmt.Sprintf("The technician is on the way for booking %s.", code)
	case StatusArrived:
		if bookingType == TypeInStore {
			return "Customer Arrived",
				fmt.Sprintf("You've been marked as arrived for booking %s.", code),
				"Customer Arrived",
				fmt.Sprintf("The customer has arrived for booking %s.", code)
		}
		return "Technician Arrived",
			fmt.Sprintf("Your technician has arrived for booking %s.", code),
			"Technician Arrived",
			fmt.Sprintf("The technician has arrived for booking %s.", code)
	case StatusChecking:
		return "Checking Started",
			fmt.Sprintf("Your technician is now checking booking %s.", code),
			"Checking Started",
			fmt.Sprintf("The technician has started checking booking %s.", code)
	case StatusRepairing:
		return "Repair Started",
			fmt.Sprintf("Repair work has started on booking %s.", code),
			"Repair Started",
			fmt.Sprintf("Repair work has started on booking %s.", code)
	case StatusCompleted:
		return "Repair Completed",
			fmt.Sprintf("Your repair for booking %s is complete.", code),
			"Repair Completed",
			fmt.Sprintf("Booking %s has been marked completed.", code)
	default:
		return "Booking Updated", fmt.Sprintf("Booking %s was updated.", code),
			"Booking Updated", fmt.Sprintf("Booking %s was updated.", code)
	}
}

func (s *service) sendTechnicianOnTheWayEmail(detail *BookingDetail) {
	_, customerName, err := s.repo.GetUserEmail(context.Background(), detail.CustomerID)
	if err != nil {
		customerName = "there"
	}

	body := template.HTML(fmt.Sprintf(`
<p style="margin:0 0 16px 0; color:#334155; font-size:15px; line-height:1.6;">Hello %s,</p>
<p style="margin:0 0 20px 0; color:#334155; font-size:15px; line-height:1.6;">
  Your technician from <strong>%s</strong> is on the way for booking <strong>%s</strong>.
</p>`,
		template.HTMLEscapeString(customerName),
		template.HTMLEscapeString(detail.ShopName),
		template.HTMLEscapeString(detail.Code),
	))

	s.sendBookingActionEmail(detail.ID, detail.CustomerID,
		fmt.Sprintf("Technician On The Way: %s", detail.Code),
		"Technician On The Way",
		fmt.Sprintf("Booking %s at %s", detail.Code, detail.ShopName),
		body,
		template.HTML("You'll be notified again once the technician arrives."),
		"View Booking",
		fmt.Sprintf("%s/customer/bookings/%s", s.srv.FrontendURL, detail.ID),
	)
}

func (s *service) sendTechnicianArrivedEmail(detail *BookingDetail) {
	_, customerName, err := s.repo.GetUserEmail(context.Background(), detail.CustomerID)
	if err != nil {
		customerName = "there"
	}

	body := template.HTML(fmt.Sprintf(`
<p style="margin:0 0 16px 0; color:#334155; font-size:15px; line-height:1.6;">Hello %s,</p>
<p style="margin:0 0 20px 0; color:#334155; font-size:15px; line-height:1.6;">
  Your technician from <strong>%s</strong> has arrived for booking <strong>%s</strong>.
</p>`,
		template.HTMLEscapeString(customerName),
		template.HTMLEscapeString(detail.ShopName),
		template.HTMLEscapeString(detail.Code),
	))

	s.sendBookingActionEmail(detail.ID, detail.CustomerID,
		fmt.Sprintf("Technician Arrived: %s", detail.Code),
		"Technician Arrived",
		fmt.Sprintf("Booking %s at %s", detail.Code, detail.ShopName),
		body,
		template.HTML("Checking will begin shortly."),
		"View Booking",
		fmt.Sprintf("%s/customer/bookings/%s", s.srv.FrontendURL, detail.ID),
	)
}

func (s *service) sendCheckingStartedEmail(detail *BookingDetail, ownerUserID uuid.UUID) {
	body := template.HTML(fmt.Sprintf(`
<p style="margin:0 0 16px 0; color:#334155; font-size:15px; line-height:1.6;">Hello,</p>
<p style="margin:0 0 20px 0; color:#334155; font-size:15px; line-height:1.6;">
  The technician has started checking booking <strong>%s</strong> for <strong>%s</strong>.
</p>`,
		template.HTMLEscapeString(detail.Code),
		template.HTMLEscapeString(detail.CustomerName),
	))

	s.sendBookingActionEmail(detail.ID, ownerUserID,
		fmt.Sprintf("Checking Started: %s", detail.Code),
		"Checking Started",
		fmt.Sprintf("Booking %s", detail.Code),
		body,
		template.HTML("Review the draft invoice and finalize it once pricing is confirmed."),
		"Review Booking",
		fmt.Sprintf("%s/shop-owner/bookings/%s", s.srv.FrontendURL, detail.ID),
	)
}

func (s *service) sendBookingCompletedEmail(detail *BookingDetail, recipientUserID uuid.UUID, recipientURL string) {
	isCustomer := recipientUserID == detail.CustomerID

	var bodyText string
	if isCustomer {
		greetingName := "there"
		if _, customerName, err := s.repo.GetUserEmail(context.Background(), detail.CustomerID); err == nil && customerName != "" {
			greetingName = customerName
		}
		bodyText = fmt.Sprintf(`
<p style="margin:0 0 16px 0; color:#334155; font-size:15px; line-height:1.6;">Hello %s,</p>
<p style="margin:0 0 20px 0; color:#334155; font-size:15px; line-height:1.6;">
  Great news! Your repair for booking <strong>%s</strong> at <strong>%s</strong> is complete.
</p>`,
			template.HTMLEscapeString(greetingName),
			template.HTMLEscapeString(detail.Code),
			template.HTMLEscapeString(detail.ShopName),
		)
	} else {
		bodyText = fmt.Sprintf(`
<p style="margin:0 0 16px 0; color:#334155; font-size:15px; line-height:1.6;">Hello,</p>
<p style="margin:0 0 20px 0; color:#334155; font-size:15px; line-height:1.6;">
  Booking <strong>%s</strong> for <strong>%s</strong> has been marked completed by the technician.
</p>`,
			template.HTMLEscapeString(detail.Code),
			template.HTMLEscapeString(detail.CustomerName),
		)
	}

	body := template.HTML(bodyText)
	if inv, err := s.repo.GetInvoiceForEmail(context.Background(), detail.ID); err == nil && inv != nil && len(inv.Items) > 0 {
		body += formatInvoiceEmailSection(inv)
	}

	s.sendBookingActionEmail(detail.ID, recipientUserID,
		fmt.Sprintf("Repair Completed: %s", detail.Code),
		"Repair Completed",
		fmt.Sprintf("Booking %s at %s", detail.Code, detail.ShopName),
		body,
		template.HTML(""),
		"View Booking",
		recipientURL,
	)
}

// ---- Shop owner operations ----

func (s *service) ListShopBookings(ctx context.Context, ownerID uuid.UUID, f BookingFilter) ([]BookingInfo, int64, error) {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return nil, 0, err
	}
	return s.repo.ListShopBookings(ctx, shopID, f)
}

func (s *service) GetShopBooking(ctx context.Context, ownerID, bookingID uuid.UUID) (*BookingDetail, error) {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	return s.repo.GetBookingAsOwner(ctx, bookingID, shopID)
}

func (s *service) GetShopBookingRepairReport(ctx context.Context, ownerID, bookingID uuid.UUID) (*BookingRepairReport, error) {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	return s.repo.GetShopRepairReport(ctx, bookingID, shopID)
}

func (s *service) ConfirmBooking(ctx context.Context, ownerID, bookingID uuid.UUID) error {
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return err
	}
	customerID, err := s.repo.ConfirmBooking(ctx, bookingID, shopID)
	if err != nil {
		return err
	}
	s.notify(customerID, notification.Event{
		ID:       bookingID.String(),
		Role:     "customer",
		Type:     "booking_confirmed",
		Title:    "Booking Confirmed",
		Body:     "Your booking has been confirmed by the shop.",
		Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID)),
	})
	if detail, derr := s.repo.GetBookingAsOwner(ctx, bookingID, shopID); derr == nil {
		go s.sendBookingConfirmedEmail(detail, customerID)
	} else {
		s.logger.Error("failed to fetch booking detail for confirmation email", zap.Error(derr))
	}
	return nil
}

func (s *service) RejectBooking(ctx context.Context, ownerID, bookingID uuid.UUID, reason string) error {
	reason, err := validation.ValidateBookingReason(reason)
	if err != nil {
		return err
	}
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return err
	}
	customerID, err := s.repo.RejectBooking(ctx, bookingID, shopID, reason)
	if err != nil {
		return err
	}
	s.notify(customerID, notification.Event{
		ID:       bookingID.String(),
		Role:     "customer",
		Type:     "booking_rejected",
		Title:    "Booking Not Accepted",
		Body:     fmt.Sprintf("Your booking was not accepted. Reason: %s", reason),
		Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID)),
	})
	if detail, derr := s.repo.GetBookingAsOwner(ctx, bookingID, shopID); derr == nil {
		go s.sendBookingRejectedEmail(detail, customerID, reason)
	} else {
		s.logger.Error("failed to fetch booking detail for rejection email", zap.Error(derr))
	}
	return nil
}

func (s *service) CancelShopBooking(ctx context.Context, ownerID, bookingID uuid.UUID, reason string) error {
	reason, err := validation.ValidateBookingReason(reason)
	if err != nil {
		return err
	}
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return err
	}
	customerID, err := s.repo.CancelBookingAsOwner(ctx, bookingID, shopID, reason)
	if err != nil {
		return err
	}
	s.notify(customerID, notification.Event{
		ID:       bookingID.String(),
		Role:     "customer",
		Type:     "booking_cancelled",
		Title:    "Booking Cancelled",
		Body:     fmt.Sprintf("Your booking has been cancelled by the shop. Reason: %s", reason),
		Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID)),
	})
	techUserIDs, terr := s.repo.GetAssignedTechnicianUserIDs(ctx, bookingID)
	if terr != nil {
		s.logger.Error("failed to fetch technicians for cancellation notification", zap.Error(terr))
	}
	for _, techUserID := range techUserIDs {
		s.notify(techUserID, notification.Event{
			ID:       bookingID.String(),
			Role:     "technician",
			Type:     "booking_cancelled",
			Title:    "Booking Cancelled",
			Body:     "This booking has been cancelled by the shop.",
			Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID)),
		})
	}
	if detail, derr := s.repo.GetBookingAsOwner(ctx, bookingID, shopID); derr == nil {
		customerURL := fmt.Sprintf("%s/customer/bookings/%s", s.srv.FrontendURL, bookingID)
		go s.sendBookingCancelledEmail(detail, customerID, "the shop", reason, customerURL)
		go s.sendTechnicianCancelledEmail(detail, techUserIDs, "the shop", reason)
	} else {
		s.logger.Error("failed to fetch booking detail for cancellation email", zap.Error(derr))
	}
	return nil
}

func (s *service) AssignTechnician(ctx context.Context, ownerID, bookingID uuid.UUID, technicianIDs []uuid.UUID) (*BookingDetail, error) {
	if len(technicianIDs) == 0 {
		return nil, ErrNoTechniciansSelected
	}
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	detail, addedTechnicianUserIDs, removedTechnicianUserIDs, isReassign, err := s.repo.AssignTechnician(ctx, bookingID, shopID, technicianIDs)
	if err != nil {
		return nil, err
	}

	// Technicians dropped from the set (a genuine reassignment) need to be
	// told their assignment was removed, separately from telling newly
	// added technicians they're now on it.
	for _, userID := range removedTechnicianUserIDs {
		s.notify(userID, notification.Event{
			ID:       bookingID.String(),
			Role:     "technician",
			Type:     "task_unassigned",
			Title:    "Task Reassigned",
			Body:     fmt.Sprintf("You're no longer assigned to booking %s.", detail.Code),
			Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID)),
		})
	}

	for _, userID := range addedTechnicianUserIDs {
		s.notify(userID, notification.Event{
			ID:       bookingID.String(),
			Role:     "technician",
			Type:     "task_assigned",
			Title:    "New Task Assigned",
			Body:     fmt.Sprintf("You've been assigned to booking %s.", detail.Code),
			Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID)),
		})
	}

	if len(removedTechnicianUserIDs) > 0 {
		go s.sendTechnicianUnassignedEmail(detail, removedTechnicianUserIDs)
	}
	if len(addedTechnicianUserIDs) > 0 {
		go s.sendTechnicianAssignedEmail(detail, addedTechnicianUserIDs)
	}

	// Resubmitting the exact same set of technicians is a no-op — nothing
	// changed, so the customer doesn't need to hear about it again.
	if len(addedTechnicianUserIDs) > 0 || len(removedTechnicianUserIDs) > 0 {
		customerEventType, customerTitle, customerBody := "booking_assigned", "Technician Assigned", "A technician has been assigned to your booking."
		if isReassign {
			customerEventType, customerTitle, customerBody = "booking_reassigned", "Technician Reassigned", "Your booking has been reassigned to a different technician."
		}
		s.notify(detail.CustomerID, notification.Event{
			ID:       bookingID.String(),
			Role:     "customer",
			Type:     customerEventType,
			Title:    customerTitle,
			Body:     customerBody,
			Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID)),
		})
	}

	return detail, nil
}

func (s *service) CreateOwnerRescheduleRequest(ctx context.Context, ownerID, bookingID uuid.UUID, proposedTime time.Time, reason string) (*RescheduleInfo, error) {
	if err := validation.ValidateFutureTime(proposedTime, "proposed_time", minBookingLeadTime, "15 minutes"); err != nil {
		return nil, err
	}
	reason, err := validation.ValidateOptionalBookingReason(reason)
	if err != nil {
		return nil, err
	}
	shopID, err := s.resolveApprovedShop(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	detail, err := s.repo.GetBookingAsOwner(ctx, bookingID, shopID)
	if err != nil {
		return nil, err
	}
	// Responder is the customer.
	info, err := s.repo.CreateRescheduleRequest(ctx, bookingID, ownerID, detail.CustomerID, proposedTime, reason, true)
	if err != nil {
		return nil, err
	}
	s.notify(detail.CustomerID, notification.Event{
		ID:    info.ID.String(),
		Role:  "customer",
		Type:  "reschedule_requested",
		Title: "Reschedule Request",
		Body:  fmt.Sprintf("The shop has requested to reschedule your booking %s.", detail.Code),
		Metadata: []byte(fmt.Sprintf(`{"reschedule_id":%q,"booking_id":%q}`,
			info.ID, bookingID)),
	})
	customerURL := fmt.Sprintf("%s/customer/bookings/%s", s.srv.FrontendURL, bookingID)
	go s.sendRescheduleRequestedEmail(detail, detail.CustomerID, "The shop", proposedTime, reason, customerURL)
	return info, nil
}

// ---- Shared ----

func (s *service) RespondRescheduleRequest(ctx context.Context, responderID, requestID uuid.UUID, approve bool, rejectionReason string) error {
	bookingID, requesterID, proposedTime, _, err := s.repo.GetRescheduleRequestForRespond(ctx, requestID, responderID)
	if err != nil {
		return err
	}

	// Either side (customer or shop owner) can be the original requester;
	// the requester's role is needed to scope their notification correctly.
	detail, derr := s.repo.GetBookingDetailByID(ctx, bookingID)
	requesterRole := "shop_owner"
	if derr == nil && requesterID == detail.CustomerID {
		requesterRole = "customer"
	}

	if approve {
		approvedRequesterID, err := s.repo.ApproveRescheduleRequest(ctx, requestID, responderID, bookingID, proposedTime)
		if err != nil {
			return err
		}
		s.notify(approvedRequesterID, notification.Event{
			ID:    requestID.String(),
			Role:  requesterRole,
			Type:  "reschedule_approved",
			Title: "Reschedule Approved",
			Body:  fmt.Sprintf("Your reschedule request has been approved. New time: %s", proposedTime.Format(time.RFC3339)),
			Metadata: []byte(fmt.Sprintf(`{"reschedule_id":%q,"booking_id":%q}`,
				requestID, bookingID)),
		})
		techUserIDs, terr := s.repo.GetAssignedTechnicianUserIDs(ctx, bookingID)
		if terr != nil {
			s.logger.Error("failed to fetch technicians for reschedule-approved notification", zap.Error(terr))
		}
		code := bookingID.String()
		if derr == nil {
			code = detail.Code
		}
		for _, techUserID := range techUserIDs {
			s.notify(techUserID, notification.Event{
				ID:       bookingID.String(),
				Role:     "technician",
				Type:     "booking_rescheduled",
				Title:    "Booking Rescheduled",
				Body:     fmt.Sprintf("Booking %s has been rescheduled to %s.", code, proposedTime.Format(time.RFC3339)),
				Metadata: []byte(fmt.Sprintf(`{"booking_id":%q}`, bookingID)),
			})
		}
		if derr == nil {
			go s.sendBookingRescheduledEmail(detail, approvedRequesterID, proposedTime, s.recipientBookingURL(detail, approvedRequesterID))
			go s.sendTechnicianRescheduledEmail(detail, techUserIDs, proposedTime)
		} else {
			s.logger.Error("failed to fetch booking detail for reschedule-approved email", zap.Error(derr))
		}
	} else {
		rejectionReason, err := validation.ValidateOptionalBookingReason(rejectionReason)
		if err != nil {
			return err
		}
		_, err = s.repo.RejectRescheduleRequest(ctx, requestID, responderID, rejectionReason)
		if err != nil {
			return err
		}
		s.notify(requesterID, notification.Event{
			ID:    requestID.String(),
			Role:  requesterRole,
			Type:  "reschedule_rejected",
			Title: "Reschedule Not Accepted",
			Body:  "Your reschedule request was not accepted.",
			Metadata: []byte(fmt.Sprintf(`{"reschedule_id":%q,"booking_id":%q}`,
				requestID, bookingID)),
		})
		if derr == nil {
			go s.sendRescheduleDeclinedEmail(detail, requesterID, rejectionReason, s.recipientBookingURL(detail, requesterID))
		} else {
			s.logger.Error("failed to fetch booking detail for reschedule-declined email", zap.Error(derr))
		}
	}
	return nil
}

// getShopOwnerUserID fetches the owner's user ID for a given shop ID.
func (s *service) getShopOwnerUserID(ctx context.Context, shopID uuid.UUID) (uuid.UUID, error) {
	return s.repo.GetShopOwnerUserID(ctx, shopID)
}
