package booking

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ChanreachTry/mending-backend/internal/db/sqlc"
)

type Repository interface {
	GetAvailableSlots(ctx context.Context, shopID uuid.UUID, date time.Time, durationMins int, excludeBookingID uuid.UUID, minLeadMinutes int, localNowMinutes int, slotIntervalMins int) ([]time.Time, error)
	GetServicesForShop(ctx context.Context, shopID uuid.UUID, serviceIDs []uuid.UUID) ([]shopService, error)
	CheckCreateBookingAllowed(ctx context.Context, input CreateBookingInput) error
	CreateBooking(ctx context.Context, input CreateBookingInput, services []shopService) (*BookingDetail, uuid.UUID, error)
	GetBookingAsCustomer(ctx context.Context, bookingID, customerID uuid.UUID) (*BookingDetail, error)
	GetBookingAsOwner(ctx context.Context, bookingID, shopID uuid.UUID) (*BookingDetail, error)
	GetBookingDetailByID(ctx context.Context, bookingID uuid.UUID) (*BookingDetail, error)
	ListCustomerBookings(ctx context.Context, customerID uuid.UUID, f BookingFilter) ([]BookingInfo, int64, error)
	ListShopBookings(ctx context.Context, shopID uuid.UUID, f BookingFilter) ([]BookingInfo, int64, error)
	IsTechnicianUserActive(ctx context.Context, technicianUserID uuid.UUID) (bool, error)
	GetTechnicianShopServiceMode(ctx context.Context, technicianUserID uuid.UUID) (string, error)
	ListTechnicianTasks(ctx context.Context, technicianUserID uuid.UUID) ([]TechnicianTaskInfo, error)
	GetTechnicianTask(ctx context.Context, taskID, technicianUserID uuid.UUID) (*TechnicianTaskDetail, error)
	AdvanceTechnicianTaskStatus(ctx context.Context, taskID, technicianUserID uuid.UUID, newStatus BookingStatus) error
	GetOwnerShopID(ctx context.Context, ownerID uuid.UUID) (shopID uuid.UUID, status string, hasShop bool, err error)
	GetShopOwnerUserID(ctx context.Context, shopID uuid.UUID) (uuid.UUID, error)
	GetShopOwnerAndStatus(ctx context.Context, shopID uuid.UUID) (ownerID uuid.UUID, status string, err error)
	ShopHasActiveTechnician(ctx context.Context, shopID uuid.UUID) (bool, error)
	GetOwnerEmailByShopID(ctx context.Context, shopID uuid.UUID) (email, fullName string, err error)
	GetUserEmail(ctx context.Context, userID uuid.UUID) (email, fullName string, err error)
	CreateNotification(ctx context.Context, userID uuid.UUID, role, notifType, title, body string, metadata []byte) error
	ConfirmBooking(ctx context.Context, bookingID, shopID uuid.UUID) (customerID uuid.UUID, err error)
	RejectBooking(ctx context.Context, bookingID, shopID uuid.UUID, reason string) (customerID uuid.UUID, err error)
	CancelBookingAsCustomer(ctx context.Context, bookingID, customerID uuid.UUID, reason string) (ownerUserID uuid.UUID, err error)
	CancelBookingAsOwner(ctx context.Context, bookingID, shopID uuid.UUID, reason string) (customerID uuid.UUID, err error)
	AssignTechnician(ctx context.Context, bookingID, shopID uuid.UUID, technicianIDs []uuid.UUID) (detail *BookingDetail, addedTechnicianUserIDs, removedTechnicianUserIDs []uuid.UUID, isReassign bool, err error)
	RescheduleDirectly(ctx context.Context, bookingID, customerID uuid.UUID, newTime time.Time) (ownerUserID uuid.UUID, err error)
	CreateRescheduleRequest(ctx context.Context, bookingID, requesterID, responderID uuid.UUID, proposedTime time.Time, reason string, isOwnerRequester bool) (*RescheduleInfo, error)
	GetRescheduleRequestForRespond(ctx context.Context, requestID, responderID uuid.UUID) (bookingID uuid.UUID, requesterID uuid.UUID, proposedTime time.Time, status string, err error)
	ApproveRescheduleRequest(ctx context.Context, requestID, responderID, bookingID uuid.UUID, proposedTime time.Time) (requesterID uuid.UUID, err error)
	RejectRescheduleRequest(ctx context.Context, requestID, responderID uuid.UUID, reason string) (requesterID uuid.UUID, err error)
	GetCustomerRepairReport(ctx context.Context, bookingID, customerID uuid.UUID) (*BookingRepairReport, error)
	GetShopRepairReport(ctx context.Context, bookingID, shopID uuid.UUID) (*BookingRepairReport, error)
	GetInvoiceForEmail(ctx context.Context, bookingID uuid.UUID) (*emailInvoice, error)
	GetAssignedTechnicianUserIDs(ctx context.Context, bookingID uuid.UUID) ([]uuid.UUID, error)
	GetVerifiedTechnicianEmails(ctx context.Context, technicianUserIDs []uuid.UUID) ([]string, error)
}

type shopService struct {
	id                uuid.UUID
	name              string
	pricingMode       string
	minPrice          string
	maxPrice          *string
	serviceType       string
	serviceMode       string
	estimatedDuration int
}

// maxPendingBookingsPerShop caps how many unconfirmed (pending) booking
// requests one customer may have open at a single shop at once, to stop
// spammed/duplicate requests piling up while still allowing legitimate
// multi-item bookings (e.g. two different devices booked separately).
const maxPendingBookingsPerShop = 3

type repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return &repository{pool: pool}
}

// GetOwnerShopID resolves the shopID and approval status for a shop owner.
func (r *repository) GetOwnerShopID(ctx context.Context, ownerID uuid.UUID) (uuid.UUID, string, bool, error) {
	row, err := sqlc.New(r.pool).GetOwnerShopState(ctx, ownerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, "", false, nil
	}
	if err != nil {
		return uuid.Nil, "", false, fmt.Errorf("get owner shop: %w", err)
	}
	return row.ID, row.Status, true, nil
}

// GetShopOwnerUserID returns the owner's user ID for a given shop ID.
func (r *repository) GetShopOwnerUserID(ctx context.Context, shopID uuid.UUID) (uuid.UUID, error) {
	ownerID, err := sqlc.New(r.pool).GetShopOwnerUserID(ctx, shopID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrShopNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("get shop owner: %w", err)
	}
	return ownerID, nil
}

// GetShopOwnerAndStatus returns the owner's user ID and approval status for a shop.
func (r *repository) GetShopOwnerAndStatus(ctx context.Context, shopID uuid.UUID) (uuid.UUID, string, error) {
	row, err := sqlc.New(r.pool).GetShopOwnerAndStatusForBooking(ctx, shopID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, "", ErrShopNotFound
	}
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("get shop owner and status: %w", err)
	}
	return row.OwnerID, row.Status, nil
}

// ShopHasActiveTechnician reports whether a shop has at least one active technician.
func (r *repository) ShopHasActiveTechnician(ctx context.Context, shopID uuid.UUID) (bool, error) {
	has, err := sqlc.New(r.pool).ShopHasActiveTechnician(ctx, shopID)
	if err != nil {
		return false, fmt.Errorf("check shop technicians: %w", err)
	}
	return has, nil
}

func (r *repository) GetOwnerEmailByShopID(ctx context.Context, shopID uuid.UUID) (string, string, error) {
	row, err := sqlc.New(r.pool).GetShopOwnerEmail(ctx, shopID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrShopNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("get owner email: %w", err)
	}
	return row.Email, row.FullName, nil
}

// GetUserEmail fetches a user's email and full name by user ID.
func (r *repository) GetUserEmail(ctx context.Context, userID uuid.UUID) (string, string, error) {
	user, err := sqlc.New(r.pool).GetUserByID(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrBookingNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("get user email: %w", err)
	}
	return user.Email.String, user.FullName, nil
}

// CreateNotification persists a notification row for in-app/notifications-page
// history. Paired with Hub.Publish (live SSE push) in service.notify — this
// is the durable half, that one is the live half; a booking action is
// considered notified once both have run.
func (r *repository) CreateNotification(ctx context.Context, userID uuid.UUID, role, notifType, title, body string, metadata []byte) error {
	_, err := sqlc.New(r.pool).CreateNotification(ctx, sqlc.CreateNotificationParams{
		UserID:   userID,
		Role:     role,
		Type:     notifType,
		Title:    title,
		Body:     body,
		Metadata: metadata,
	})
	if err != nil {
		return fmt.Errorf("create notification: %w", err)
	}
	return nil
}

// GetAvailableSlots returns interval-based time slots where at least one technician
// is available for the given duration on the requested date (UTC).
// excludeBookingID (pass uuid.Nil for none) excludes that booking's own
// current technician assignment from the busy-window check, so rescheduling
// a booking doesn't show its own existing slot as unavailable. minLeadMinutes
// overrides the default 15-minute lead time (pass 0 for the default).
func (r *repository) GetAvailableSlots(ctx context.Context, shopID uuid.UUID, date time.Time, durationMins int, excludeBookingID uuid.UUID, minLeadMinutes int, localNowMinutes int, slotIntervalMins int) ([]time.Time, error) {
	q := sqlc.New(r.pool)
	dow := int16(date.Weekday()) // 0=Sun … 6=Sat — matches DB constraint

	// 1. Shop operating hours for this day.
	hours, err := q.GetShopOperatingHoursForDay(ctx, sqlc.GetShopOperatingHoursForDayParams{
		ShopID: shopID, DayOfWeek: dow,
	})
	if errors.Is(err, pgx.ErrNoRows) || hours.IsClosed {
		return nil, nil // shop closed or no hours configured
	}
	if err != nil {
		return nil, fmt.Errorf("get shop hours: %w", err)
	}

	// 2. Active technician schedules for this shop on this day.
	schedules, err := q.ListActiveTechnicianSchedulesForDay(ctx, sqlc.ListActiveTechnicianSchedulesForDayParams{
		ShopID: shopID, DayOfWeek: dow,
	})
	if err != nil {
		return nil, fmt.Errorf("get technician schedules: %w", err)
	}
	if len(schedules) == 0 {
		return nil, nil // no active technicians with schedules on this day
	}

	// 3. Busy windows for all technicians of this shop on this date.
	// dateStart must be a real, correctly-zoned instant, not UTC-midnight of
	// the naive date — busy windows below come from bookings.scheduled_time,
	// a true timestamptz, so slot times built from dateStart need to be true
	// instants too, or the overlap comparison below silently compares
	// unrelated moments and never detects a real conflict.
	dateStart := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, shopLocalTime)
	dateEnd := dateStart.Add(24 * time.Hour)

	type busyWindow struct {
		techID uuid.UUID
		from   time.Time
		to     time.Time
	}
	busyRows, err := q.ListShopBusyWindows(ctx, sqlc.ListShopBusyWindowsParams{
		ShopID: shopID, DateEnd: dateEnd, DateStart: dateStart, ExcludeBookingID: excludeBookingID,
	})
	if err != nil {
		return nil, fmt.Errorf("get busy windows: %w", err)
	}
	busyByTech := make(map[uuid.UUID][]busyWindow)
	for _, bw := range busyRows {
		busyByTech[bw.TechnicianID] = append(busyByTech[bw.TechnicianID], busyWindow{
			techID: bw.TechnicianID, from: bw.BusyFrom, to: bw.BusyTo,
		})
	}

	// 4. Generate 30-min slots and keep only those with at least one free technician.
	shopOpenMin := int(hours.OpenTime.Microseconds / 1_000_000 / 60)
	shopCloseMin := int(hours.CloseTime.Microseconds / 1_000_000 / 60)
	leadTime := minBookingLeadTime
	if minLeadMinutes > 0 {
		leadTime = time.Duration(minLeadMinutes) * time.Minute
	}
	var minBookingTime time.Time
	if localNowMinutes >= 0 {
		// Client provided its local wall-clock time as minutes-from-midnight.
		// dateStart is a real shopLocalTime instant, so adding local minutes
		// directly still yields a correct real instant to compare against.
		minBookingTime = dateStart.Add(time.Duration(localNowMinutes)*time.Minute + leadTime)
	} else {
		minBookingTime = time.Now().UTC().Add(leadTime)
	}

	interval := slotIntervalMins
	if interval < 1 {
		interval = 15
	}

	var slots []time.Time
	for slotMin := shopOpenMin; slotMin <= shopCloseMin; slotMin += interval {
		slotStart := dateStart.Add(time.Duration(slotMin) * time.Minute)
		slotEnd := slotStart.Add(time.Duration(durationMins) * time.Minute)

		if slotStart.Before(minBookingTime) {
			continue
		}

		for _, ts := range schedules {
			startMin := int(ts.StartTime.Microseconds / 1_000_000 / 60)
			endMin := int(ts.EndTime.Microseconds / 1_000_000 / 60)
			// When overtime bookings are allowed, only the slot's start needs
			// to fit the technician's schedule — the job may run past their
			// scheduled end. Otherwise the full duration must fit before it.
			scheduleFitEnd := endMin - durationMins
			if allowOvertimeBookings {
				scheduleFitEnd = endMin
			}
			if slotMin < startMin || slotMin > scheduleFitEnd {
				continue
			}
			// conflictEnd is what's compared against other bookings' busy
			// windows below. When duration conflicts aren't enforced, only
			// the slot's start instant is checked — not its full estimated
			// duration — so the slot is only excluded if a technician is
			// already busy at that exact moment, not for its whole span.
			conflictEnd := slotEnd
			if !checkEstimatedDurationConflicts {
				conflictEnd = slotStart.Add(time.Microsecond)
			}
			busy := false
			for _, bw := range busyByTech[ts.TechnicianID] {
				if slotStart.Before(bw.to) && conflictEnd.After(bw.from) {
					busy = true
					break
				}
			}
			if !busy {
				slots = append(slots, slotStart)
				break // at least one free technician — slot is available
			}
		}
	}
	return slots, nil
}

// checkSlotAvailable returns true if at least one active technician at shopID
// is free for the given scheduled_time and duration. excludeBookingID lets a
// reschedule flow exclude that booking's own current assignment from the
// conflict check (pass uuid.Nil when no exclusion needed).
func (r *repository) checkSlotAvailable(ctx context.Context, shopID uuid.UUID, scheduledTime time.Time, durationMins int, excludeBookingID uuid.UUID) (bool, error) {
	return r.checkSlotAvailableQ(ctx, sqlc.New(r.pool), shopID, scheduledTime, durationMins, excludeBookingID)
}

func (r *repository) checkSlotAvailableQ(ctx context.Context, q *sqlc.Queries, shopID uuid.UUID, scheduledTime time.Time, durationMins int, excludeBookingID uuid.UUID) (bool, error) {
	// endTime is the candidate's real job end. scheduleFitEnd is only used to
	// check the slot starts within the technician's scheduled hours; when
	// overtime is allowed it collapses to scheduledTime itself, i.e. only the
	// start needs to fit, the job may run past the technician's schedule end.
	endTime := scheduledTime.Add(time.Duration(durationMins) * time.Minute)
	scheduleFitEnd := endTime
	if allowOvertimeBookings {
		scheduleFitEnd = scheduledTime
	}
	// conflictEnd is what's checked against other bookings' reserved windows.
	// When duration conflicts aren't enforced, the candidate's own estimated
	// duration doesn't reserve anything — only its start instant is checked
	// against other bookings' windows, so it collapses to scheduledTime (plus
	// a microsecond so an existing booking starting at this exact instant
	// still correctly counts as a conflict).
	conflictEnd := endTime
	if !checkEstimatedDurationConflicts {
		conflictEnd = scheduledTime.Add(time.Microsecond)
	}
	available, err := q.CheckShopSlotAvailable(ctx, sqlc.CheckShopSlotAvailableParams{
		ShopID:           shopID,
		ScheduledTime:    scheduledTime,
		EndTimeOfDay:     scheduleFitEnd,
		ExcludeBookingID: excludeBookingID,
		EndTime:          conflictEnd,
	})
	if err != nil {
		return false, fmt.Errorf("check slot available: %w", err)
	}
	return available, nil
}

// checkTechnicianAvailableQ checks if a specific technician is free at
// scheduledTime for durationMins, excluding the given bookingID from conflict
// checks (pass uuid.Nil when no exclusion needed).
func (r *repository) checkTechnicianAvailableQ(ctx context.Context, q *sqlc.Queries, techID uuid.UUID, scheduledTime time.Time, durationMins int, excludeBookingID uuid.UUID) (bool, error) {
	// See checkSlotAvailableQ above for why scheduleFitEnd and endTime can
	// differ when overtime bookings are allowed.
	endTime := scheduledTime.Add(time.Duration(durationMins) * time.Minute)
	scheduleFitEnd := endTime
	if allowOvertimeBookings {
		scheduleFitEnd = scheduledTime
	}
	// See checkSlotAvailableQ above for why conflictEnd can differ from the
	// candidate's real end time when duration conflicts aren't enforced.
	conflictEnd := endTime
	if !checkEstimatedDurationConflicts {
		conflictEnd = scheduledTime.Add(time.Microsecond)
	}
	available, err := q.CheckTechnicianAvailable(ctx, sqlc.CheckTechnicianAvailableParams{
		TechnicianID:     techID,
		ScheduledTime:    scheduledTime,
		EndTimeOfDay:     scheduleFitEnd,
		ExcludeBookingID: excludeBookingID,
		EndTime:          conflictEnd,
	})
	if err != nil {
		return false, fmt.Errorf("check technician available: %w", err)
	}
	return available, nil
}

// GetServicesForShop fetches and validates that all requested service IDs
// belong to the shop and are active.
func (r *repository) GetServicesForShop(ctx context.Context, shopID uuid.UUID, serviceIDs []uuid.UUID) ([]shopService, error) {
	rows, err := sqlc.New(r.pool).ListServicesByIDsForShop(ctx, sqlc.ListServicesByIDsForShopParams{
		Ids: serviceIDs, ShopID: shopID,
	})
	if err != nil {
		return nil, fmt.Errorf("get services: %w", err)
	}
	svcs := make([]shopService, 0, len(rows))
	for _, row := range rows {
		s := shopService{
			id:                row.ID,
			name:              row.Name,
			pricingMode:       row.PricingMode,
			minPrice:          row.MinPrice,
			serviceType:       row.ServiceType,
			serviceMode:       row.ServiceMode,
			estimatedDuration: int(row.EstimatedDuration),
		}
		if row.MaxPrice != "" {
			maxPrice := row.MaxPrice
			s.maxPrice = &maxPrice
		}
		svcs = append(svcs, s)
	}
	return svcs, nil
}

func (r *repository) CheckCreateBookingAllowed(ctx context.Context, input CreateBookingInput) error {
	q := sqlc.New(r.pool)

	isDuplicate, err := q.CheckDuplicateBookingRequest(ctx, sqlc.CheckDuplicateBookingRequestParams{
		CustomerID:       input.CustomerID,
		ShopID:           input.ShopID,
		ScheduledTime:    input.ScheduledTime,
		Type:             sqlc.BookingType(input.Type),
		ExcludeBookingID: uuid.Nil,
	})
	if err != nil {
		return fmt.Errorf("check duplicate booking: %w", err)
	}
	if isDuplicate {
		return ErrDuplicateBookingRequest
	}

	pendingCount, err := q.CountPendingCustomerBookingsAtShop(ctx, sqlc.CountPendingCustomerBookingsAtShopParams{
		CustomerID: input.CustomerID,
		ShopID:     input.ShopID,
	})
	if err != nil {
		return fmt.Errorf("count pending bookings: %w", err)
	}
	if pendingCount >= maxPendingBookingsPerShop {
		return ErrTooManyPendingBookings
	}

	return nil
}

// CreateBooking inserts a new booking with its service lines inside a
// transaction. Returns the full detail and the shop owner's user ID
// (needed for notification).
func (r *repository) CreateBooking(ctx context.Context, input CreateBookingInput, services []shopService) (*BookingDetail, uuid.UUID, error) {
	// Build a lookup map and compute total duration.
	svcMap := make(map[uuid.UUID]shopService, len(services))
	for _, s := range services {
		svcMap[s.id] = s
	}
	totalDuration := 0
	for _, si := range input.Services {
		s := svcMap[si.ServiceID]
		totalDuration += s.estimatedDuration * si.Quantity
	}

	code, err := generateCode("BK")
	if err != nil {
		return nil, uuid.Nil, err
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	qtx := sqlc.New(tx)

	// Serialize concurrent create-booking attempts by this customer at this
	// shop (regardless of requested time) before doing any other work, so the
	// duplicate and pending-count checks below are race-free.
	lockKey := fmt.Sprintf("booking:%s:%s", input.CustomerID, input.ShopID)
	if err := qtx.AcquireBookingCreationLock(ctx, lockKey); err != nil {
		return nil, uuid.Nil, fmt.Errorf("acquire booking lock: %w", err)
	}
	isDuplicate, err := qtx.CheckDuplicateBookingRequest(ctx, sqlc.CheckDuplicateBookingRequestParams{
		CustomerID: input.CustomerID, ShopID: input.ShopID, ScheduledTime: input.ScheduledTime,
		Type: sqlc.BookingType(input.Type), ExcludeBookingID: uuid.Nil,
	})
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("check duplicate booking: %w", err)
	}
	if isDuplicate {
		return nil, uuid.Nil, ErrDuplicateBookingRequest
	}
	pendingCount, err := qtx.CountPendingCustomerBookingsAtShop(ctx, sqlc.CountPendingCustomerBookingsAtShopParams{
		CustomerID: input.CustomerID, ShopID: input.ShopID,
	})
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("count pending bookings: %w", err)
	}
	if pendingCount >= maxPendingBookingsPerShop {
		return nil, uuid.Nil, ErrTooManyPendingBookings
	}

	// Verify slot is still available before inserting.
	available, err := r.checkSlotAvailableQ(ctx, qtx, input.ShopID, input.ScheduledTime, totalDuration, uuid.Nil)
	if err != nil {
		return nil, uuid.Nil, err
	}
	if !available {
		return nil, uuid.Nil, ErrSlotUnavailable
	}

	// Fetch shop owner ID for the service-layer notification.
	ownerUserID, err := qtx.GetShopOwnerUserID(ctx, input.ShopID)
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("get shop owner: %w", err)
	}

	var bookingID uuid.UUID
	if input.Type == TypeOnSite {
		bookingID, err = qtx.InsertOnSiteBooking(ctx, sqlc.InsertOnSiteBookingParams{
			Code:                   code,
			CustomerID:             input.CustomerID,
			ShopID:                 input.ShopID,
			Type:                   sqlc.BookingType(input.Type),
			ScheduledTime:          input.ScheduledTime,
			TotalEstimatedDuration: int32(totalDuration),
			AddressLine:            pgtype.Text{String: input.AddressLine, Valid: true},
			Longitude:              input.Longitude,
			Latitude:               input.Latitude,
			PhoneNumber:            input.PhoneNumber,
			CustomerNote:           input.CustomerNote,
		})
		if err != nil {
			return nil, uuid.Nil, fmt.Errorf("insert booking: %w", err)
		}
	} else {
		bookingID, err = qtx.InsertInStoreBooking(ctx, sqlc.InsertInStoreBookingParams{
			Code:                   code,
			CustomerID:             input.CustomerID,
			ShopID:                 input.ShopID,
			Type:                   sqlc.BookingType(input.Type),
			ScheduledTime:          input.ScheduledTime,
			TotalEstimatedDuration: int32(totalDuration),
			PhoneNumber:            input.PhoneNumber,
			CustomerNote:           input.CustomerNote,
		})
		if err != nil {
			return nil, uuid.Nil, fmt.Errorf("insert booking: %w", err)
		}
	}

	for _, si := range input.Services {
		s := svcMap[si.ServiceID]
		maxPrice := ""
		if s.maxPrice != nil {
			maxPrice = *s.maxPrice
		}
		if err := qtx.InsertBookingService(ctx, sqlc.InsertBookingServiceParams{
			BookingID:         bookingID,
			ServiceID:         pgtype.UUID{Bytes: si.ServiceID, Valid: true},
			ServiceName:       s.name,
			PricingMode:       sqlc.PricingMode(s.pricingMode),
			MinPrice:          s.minPrice,
			MaxPrice:          maxPrice,
			ServiceType:       sqlc.ServiceType(s.serviceType),
			Quantity:          int32(si.Quantity),
			EstimatedDuration: pgtype.Int4{Int32: int32(s.estimatedDuration), Valid: true},
		}); err != nil {
			return nil, uuid.Nil, fmt.Errorf("insert booking service: %w", err)
		}
	}

	for _, imageURL := range input.ImageURLs {
		if err := qtx.InsertBookingImage(ctx, sqlc.InsertBookingImageParams{
			BookingID: bookingID, ImageUrl: imageURL,
		}); err != nil {
			return nil, uuid.Nil, fmt.Errorf("insert booking image: %w", err)
		}
	}

	if _, err := qtx.CreateNotification(ctx, sqlc.CreateNotificationParams{
		UserID:   ownerUserID,
		Role:     "shop_owner",
		Type:     "booking_created",
		Title:    "New Booking Request",
		Body:     fmt.Sprintf("A new booking (%s) has been requested.", code),
		Metadata: []byte(fmt.Sprintf(`{"booking_id":%q,"booking_code":%q}`, bookingID, code)),
	}); err != nil {
		return nil, uuid.Nil, fmt.Errorf("create notification: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, uuid.Nil, fmt.Errorf("commit tx: %w", err)
	}

	detail, err := r.GetBookingAsCustomer(ctx, bookingID, input.CustomerID)
	if err != nil {
		return nil, ownerUserID, err
	}
	return detail, ownerUserID, nil
}

// GetBookingAsCustomer fetches a booking detail, ensuring the caller is the customer.
func (r *repository) GetBookingAsCustomer(ctx context.Context, bookingID, customerID uuid.UUID) (*BookingDetail, error) {
	row, err := sqlc.New(r.pool).GetBookingDetailForCustomer(ctx, sqlc.GetBookingDetailForCustomerParams{
		BookingID: bookingID, CustomerID: customerID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrBookingNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get booking: %w", err)
	}
	d := &BookingDetail{
		BookingInfo: BookingInfo{
			ID:                      row.ID,
			Code:                    row.Code,
			ShopID:                  row.ShopID,
			ShopName:                row.ShopName,
			ShopProfileImageURL:     row.ShopProfileImageUrl,
			CustomerID:              row.CustomerID,
			CustomerName:            row.CustomerName,
			CustomerProfileImageURL: row.CustomerProfileImageUrl,
			Type:                    BookingType(row.BType),
			Status:                  BookingStatus(row.BStatus),
			ScheduledTime:           row.ScheduledTime,
			TotalEstimatedDuration:  int(row.TotalEstimatedDuration),
			CreatedAt:               row.CreatedAt,
		},
		AddressLine:        row.AddressLine,
		Latitude:           row.Latitude,
		Longitude:          row.Longitude,
		PhoneNumber:        row.PhoneNumber,
		CustomerNote:       row.CustomerNote,
		CancellationReason: row.CancellationReason,
		RejectionReason:    row.RejectionReason,
		UpdatedAt:          row.UpdatedAt,
	}
	return r.fillBookingDetail(ctx, d)
}

// GetBookingAsOwner fetches a booking detail, ensuring the booking belongs to the owner's shop.
func (r *repository) GetBookingAsOwner(ctx context.Context, bookingID, shopID uuid.UUID) (*BookingDetail, error) {
	row, err := sqlc.New(r.pool).GetBookingDetailForShop(ctx, sqlc.GetBookingDetailForShopParams{
		BookingID: bookingID, ShopID: shopID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrBookingNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get booking: %w", err)
	}
	d := &BookingDetail{
		BookingInfo: BookingInfo{
			ID:                      row.ID,
			Code:                    row.Code,
			ShopID:                  row.ShopID,
			ShopName:                row.ShopName,
			ShopProfileImageURL:     row.ShopProfileImageUrl,
			CustomerID:              row.CustomerID,
			CustomerName:            row.CustomerName,
			CustomerProfileImageURL: row.CustomerProfileImageUrl,
			Type:                    BookingType(row.BType),
			Status:                  BookingStatus(row.BStatus),
			ScheduledTime:           row.ScheduledTime,
			TotalEstimatedDuration:  int(row.TotalEstimatedDuration),
			CreatedAt:               row.CreatedAt,
		},
		AddressLine:        row.AddressLine,
		Latitude:           row.Latitude,
		Longitude:          row.Longitude,
		PhoneNumber:        row.PhoneNumber,
		CustomerNote:       row.CustomerNote,
		CancellationReason: row.CancellationReason,
		RejectionReason:    row.RejectionReason,
		UpdatedAt:          row.UpdatedAt,
	}
	return r.fillBookingDetail(ctx, d)
}

// GetBookingDetailByID fetches a booking detail unscoped by caller, for
// internal use building notification/email content after an action has
// already been authorized elsewhere. Never call this directly from a
// handler — use GetBookingAsCustomer/GetBookingAsOwner there instead.
func (r *repository) GetBookingDetailByID(ctx context.Context, bookingID uuid.UUID) (*BookingDetail, error) {
	row, err := sqlc.New(r.pool).GetBookingDetailByID(ctx, bookingID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrBookingNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get booking: %w", err)
	}
	d := &BookingDetail{
		BookingInfo: BookingInfo{
			ID:                      row.ID,
			Code:                    row.Code,
			ShopID:                  row.ShopID,
			ShopName:                row.ShopName,
			ShopProfileImageURL:     row.ShopProfileImageUrl,
			CustomerID:              row.CustomerID,
			CustomerName:            row.CustomerName,
			CustomerProfileImageURL: row.CustomerProfileImageUrl,
			Type:                    BookingType(row.BType),
			Status:                  BookingStatus(row.BStatus),
			ScheduledTime:           row.ScheduledTime,
			TotalEstimatedDuration:  int(row.TotalEstimatedDuration),
			CreatedAt:               row.CreatedAt,
		},
		AddressLine:        row.AddressLine,
		Latitude:           row.Latitude,
		Longitude:          row.Longitude,
		PhoneNumber:        row.PhoneNumber,
		CustomerNote:       row.CustomerNote,
		CancellationReason: row.CancellationReason,
		RejectionReason:    row.RejectionReason,
		UpdatedAt:          row.UpdatedAt,
	}
	return r.fillBookingDetail(ctx, d)
}

func (r *repository) fillBookingDetail(ctx context.Context, d *BookingDetail) (*BookingDetail, error) {
	var err error
	d.Services, err = r.fetchServices(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	d.Images, err = r.fetchImages(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	d.AssignedTechnicians, err = r.fetchAssignedTechnicians(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	d.PendingReschedule, err = r.fetchPendingReschedule(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	d.StatusLogs, err = r.fetchStatusLogs(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	return d, nil
}

// fetchStatusLogs returns every status_logs row for a booking, including
// technician notes ("To Customer" messages) — used by the customer booking
// detail page's note/chat view.
func (r *repository) fetchStatusLogs(ctx context.Context, bookingID uuid.UUID) ([]BookingStatusLog, error) {
	rows, err := sqlc.New(r.pool).ListBookingStatusLogs(ctx, bookingID)
	if err != nil {
		return nil, fmt.Errorf("query status logs: %w", err)
	}
	logs := make([]BookingStatusLog, 0, len(rows))
	for _, row := range rows {
		sl := BookingStatusLog{ID: row.ID, Status: row.Status, CreatedAt: row.CreatedAt}
		if row.Note.Valid {
			note := row.Note.String
			sl.Note = &note
		}
		if row.TechnicianName.Valid {
			name := row.TechnicianName.String
			sl.TechnicianName = &name
		}
		if row.TechnicianUserID.Valid {
			userID := uuid.UUID(row.TechnicianUserID.Bytes)
			sl.TechnicianUserID = &userID
		}
		logs = append(logs, sl)
	}
	return logs, nil
}

func (r *repository) fetchPendingReschedule(ctx context.Context, bookingID uuid.UUID) (*RescheduleInfo, error) {
	row, err := sqlc.New(r.pool).GetPendingRescheduleRequestForBooking(ctx, bookingID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query pending reschedule: %w", err)
	}
	info := &RescheduleInfo{
		ID:              row.ID,
		BookingID:       row.BookingID,
		RequesterID:     row.RequesterID,
		RequesterName:   row.RequesterName,
		ProposedTime:    row.ProposedTime,
		Reason:          row.Reason,
		RejectionReason: row.RejectionReason,
		Status:          row.RrStatus,
		RequestedAt:     row.RequestedAt,
	}
	if row.ResponderID.Valid {
		info.ResponderID = uuid.UUID(row.ResponderID.Bytes)
	}
	return info, nil
}

func (r *repository) fetchImages(ctx context.Context, bookingID uuid.UUID) ([]string, error) {
	images, err := sqlc.New(r.pool).ListBookingImages(ctx, bookingID)
	if err != nil {
		return nil, fmt.Errorf("query booking images: %w", err)
	}
	return images, nil
}

func (r *repository) fetchServices(ctx context.Context, bookingID uuid.UUID) ([]ServiceDetail, error) {
	rows, err := sqlc.New(r.pool).ListBookingServiceLines(ctx, bookingID)
	if err != nil {
		return nil, fmt.Errorf("query booking services: %w", err)
	}
	svcs := make([]ServiceDetail, 0, len(rows))
	for _, row := range rows {
		sd := ServiceDetail{
			ID:          row.ID,
			ServiceName: row.ServiceName,
			PricingMode: row.BsPricingMode,
			MinPrice:    row.BsMinPrice,
			ServiceType: row.BsServiceType,
			Quantity:    int(row.Quantity),
			Status:      row.BsStatus,
		}
		if row.EstimatedDuration.Valid {
			duration := int(row.EstimatedDuration.Int32)
			sd.EstimatedDuration = &duration
		}
		if row.ServiceID.Valid {
			id := uuid.UUID(row.ServiceID.Bytes)
			sd.ServiceID = &id
		}
		if row.MaxPrice != "" {
			maxPrice := row.MaxPrice
			sd.MaxPrice = &maxPrice
		}
		svcs = append(svcs, sd)
	}
	return svcs, nil
}

func (r *repository) fetchAssignedTechnicians(ctx context.Context, bookingID uuid.UUID) ([]TechnicianBrief, error) {
	rows, err := sqlc.New(r.pool).ListTaskAssignedTechnicians(ctx, bookingID)
	if err != nil {
		return nil, fmt.Errorf("fetch assigned technicians: %w", err)
	}
	techs := make([]TechnicianBrief, 0, len(rows))
	for _, row := range rows {
		techs = append(techs, TechnicianBrief{
			ID:              row.ID,
			UserID:          row.UserID,
			FullName:        row.FullName,
			Phone:           row.PhoneNumber,
			ProfileImageURL: row.ProfileImageUrl,
		})
	}
	return techs, nil
}

func normalizePaging(f BookingFilter) (pageSize, offset int) {
	pageSize = f.PageSize
	if pageSize < 1 || pageSize > 50 {
		pageSize = 20
	}
	page := f.Page
	if page < 1 {
		page = 1
	}
	offset = (page - 1) * pageSize
	return pageSize, offset
}

// ListCustomerBookings returns paginated bookings for a customer.
func (r *repository) ListCustomerBookings(ctx context.Context, customerID uuid.UUID, f BookingFilter) ([]BookingInfo, int64, error) {
	pageSize, offset := normalizePaging(f)
	rows, err := sqlc.New(r.pool).ListCustomerBookings(ctx, sqlc.ListCustomerBookingsParams{
		CustomerID: customerID,
		Status:     f.Status,
		Search:     f.Search,
		PageOffset: int32(offset),
		PageLimit:  int32(pageSize),
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list bookings: %w", err)
	}
	items := make([]BookingInfo, 0, len(rows))
	var total int64
	for _, row := range rows {
		items = append(items, BookingInfo{
			ID:                      row.ID,
			Code:                    row.Code,
			ShopID:                  row.ShopID,
			ShopName:                row.ShopName,
			ShopProfileImageURL:     row.ShopProfileImageUrl,
			CustomerID:              row.CustomerID,
			CustomerName:            row.CustomerName,
			CustomerProfileImageURL: row.CustomerProfileImageUrl,
			Type:                    BookingType(row.BType),
			Status:                  BookingStatus(row.BStatus),
			ScheduledTime:           row.ScheduledTime,
			TotalEstimatedDuration:  int(row.TotalEstimatedDuration),
			ServiceNames:            row.ServiceNames,
			TechnicianNames:         row.TechnicianNames,
			CreatedAt:               row.CreatedAt,
			UpdatedAt:               row.UpdatedAt,
		})
		total = row.TotalCount
	}
	return items, total, nil
}

// ListShopBookings returns paginated bookings for a shop.
func (r *repository) ListShopBookings(ctx context.Context, shopID uuid.UUID, f BookingFilter) ([]BookingInfo, int64, error) {
	pageSize, offset := normalizePaging(f)
	rows, err := sqlc.New(r.pool).ListShopBookings(ctx, sqlc.ListShopBookingsParams{
		ShopID:     shopID,
		Status:     f.Status,
		PageOffset: int32(offset),
		PageLimit:  int32(pageSize),
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list bookings: %w", err)
	}
	items := make([]BookingInfo, 0, len(rows))
	var total int64
	for _, row := range rows {
		info := BookingInfo{
			ID:                      row.ID,
			Code:                    row.Code,
			ShopID:                  row.ShopID,
			ShopName:                row.ShopName,
			ShopProfileImageURL:     row.ShopProfileImageUrl,
			CustomerID:              row.CustomerID,
			CustomerName:            row.CustomerName,
			CustomerProfileImageURL: row.CustomerProfileImageUrl,
			Type:                    BookingType(row.BType),
			Status:                  BookingStatus(row.BStatus),
			ScheduledTime:           row.ScheduledTime,
			TotalEstimatedDuration:  int(row.TotalEstimatedDuration),
			ServiceNames:            row.ServiceNames,
			AddressLine:             row.AddressLine,
			ShopAddressLine:         row.ShopAddressLine,
			EstimatedMinTotal:       row.EstimatedMinTotal,
			EstimatedMaxTotal:       row.EstimatedMaxTotal,
			TechnicianName:          row.TechnicianName,
			TechnicianNames:         row.TechnicianNames,
			PhoneNumber:             row.PhoneNumber,
			CreatedAt:               row.CreatedAt,
			UpdatedAt:               row.UpdatedAt,
		}
		if row.InvoiceTotal >= 0 {
			invoiceTotal := row.InvoiceTotal
			info.InvoiceTotal = &invoiceTotal
		}
		if row.ActualDurationMinutes >= 0 {
			actualDurationMinutes := int(row.ActualDurationMinutes)
			info.ActualDurationMinutes = &actualDurationMinutes
		}
		items = append(items, info)
		total = row.TotalCount
	}
	return items, total, nil
}

// getBookingParties fetches the customer, shop, and owner user IDs plus status
// for a booking. Used internally for permission checks and notifications.
func (r *repository) getBookingParties(ctx context.Context, bookingID uuid.UUID) (customerID, shopID, ownerUserID uuid.UUID, status, bookingType string, err error) {
	row, qerr := sqlc.New(r.pool).GetBookingParties(ctx, bookingID)
	if errors.Is(qerr, pgx.ErrNoRows) {
		return uuid.Nil, uuid.Nil, uuid.Nil, "", "", ErrBookingNotFound
	}
	if qerr != nil {
		return uuid.Nil, uuid.Nil, uuid.Nil, "", "", fmt.Errorf("get booking parties: %w", qerr)
	}
	return row.CustomerID, row.ShopID, row.OwnerUserID, row.BStatus, row.BType, nil
}

// expirePendingReschedule auto-declines any reschedule request still
// awaiting a response once the booking has just been rejected or
// cancelled, so a stale "pending" proposal can't later be approved against
// a booking that's no longer active. Best-effort: the booking action that
// triggered this has already succeeded, so a failure here is swallowed
// rather than surfaced as an API error.
func (r *repository) expirePendingReschedule(ctx context.Context, bookingID uuid.UUID) {
	_ = sqlc.New(r.pool).ExpirePendingRescheduleRequests(ctx, bookingID)
}

// ConfirmBooking transitions a pending booking to confirmed.
func (r *repository) ConfirmBooking(ctx context.Context, bookingID, shopID uuid.UUID) (uuid.UUID, error) {
	customerID, bShopID, _, status, _, err := r.getBookingParties(ctx, bookingID)
	if err != nil {
		return uuid.Nil, err
	}
	if bShopID != shopID {
		return uuid.Nil, ErrBookingNotFound
	}
	if status != string(StatusPending) {
		return uuid.Nil, ErrInvalidBookingStatus
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	qtx := sqlc.New(tx)

	if err := qtx.SetBookingStatus(ctx, sqlc.SetBookingStatusParams{
		Status: sqlc.BookingStatus(StatusConfirmed), ID: bookingID,
	}); err != nil {
		return uuid.Nil, fmt.Errorf("confirm booking: %w", err)
	}
	if err := qtx.InsertBookingStatusLog(ctx, sqlc.InsertBookingStatusLogParams{
		BookingID: bookingID, Status: sqlc.BookingStatus(StatusConfirmed), Note: "",
	}); err != nil {
		return uuid.Nil, fmt.Errorf("log status: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, fmt.Errorf("commit tx: %w", err)
	}
	return customerID, nil
}

// RejectBooking transitions a pending booking to rejected.
func (r *repository) RejectBooking(ctx context.Context, bookingID, shopID uuid.UUID, reason string) (uuid.UUID, error) {
	customerID, bShopID, _, status, _, err := r.getBookingParties(ctx, bookingID)
	if err != nil {
		return uuid.Nil, err
	}
	if bShopID != shopID {
		return uuid.Nil, ErrBookingNotFound
	}
	if status != string(StatusPending) {
		return uuid.Nil, ErrInvalidBookingStatus
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	qtx := sqlc.New(tx)

	if err := qtx.RejectBookingWithReason(ctx, sqlc.RejectBookingWithReasonParams{
		Reason: pgtype.Text{String: reason, Valid: true}, ID: bookingID,
	}); err != nil {
		return uuid.Nil, fmt.Errorf("reject booking: %w", err)
	}
	if err := qtx.InsertBookingStatusLog(ctx, sqlc.InsertBookingStatusLogParams{
		BookingID: bookingID, Status: sqlc.BookingStatus(StatusRejected), Note: reason,
	}); err != nil {
		return uuid.Nil, fmt.Errorf("log status: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, fmt.Errorf("commit tx: %w", err)
	}

	r.expirePendingReschedule(ctx, bookingID)
	return customerID, nil
}

// CancelBookingAsCustomer cancels a booking by the customer. Allowed any
// time up to the same cutoff as a customer reschedule (see
// customerCancelAllowed), plus the pending stage.
func (r *repository) CancelBookingAsCustomer(ctx context.Context, bookingID, customerID uuid.UUID, reason string) (uuid.UUID, error) {
	_, _, ownerUserID, status, bookingType, err := r.getBookingParties(ctx, bookingID)
	if err != nil {
		return uuid.Nil, err
	}
	// Verify the caller is actually the customer for this booking.
	actualCustomer, err := sqlc.New(r.pool).GetBookingCustomerID(ctx, bookingID)
	if err != nil {
		return uuid.Nil, ErrBookingNotFound
	}
	if actualCustomer != customerID {
		return uuid.Nil, ErrForbidden
	}
	if !customerCancelAllowed(BookingStatus(status), BookingType(bookingType)) {
		return uuid.Nil, ErrInvalidBookingStatus
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	qtx := sqlc.New(tx)

	if err := qtx.CancelBookingWithReason(ctx, sqlc.CancelBookingWithReasonParams{
		Reason: pgtype.Text{String: reason, Valid: true}, ID: bookingID,
	}); err != nil {
		return uuid.Nil, fmt.Errorf("cancel booking: %w", err)
	}
	if err := qtx.InsertBookingStatusLog(ctx, sqlc.InsertBookingStatusLogParams{
		BookingID: bookingID, Status: sqlc.BookingStatus(StatusCancelled), Note: reason,
	}); err != nil {
		return uuid.Nil, fmt.Errorf("log status: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, fmt.Errorf("commit tx: %w", err)
	}

	r.expirePendingReschedule(ctx, bookingID)
	return ownerUserID, nil
}

// CancelBookingAsOwner cancels a booking by the shop owner. Allowed any
// time up to the same cutoff as an owner reschedule (see
// ownerCancelAllowed) — i.e. up to and including "checking", not once
// repair work has begun.
func (r *repository) CancelBookingAsOwner(ctx context.Context, bookingID, shopID uuid.UUID, reason string) (uuid.UUID, error) {
	customerID, bShopID, _, status, _, err := r.getBookingParties(ctx, bookingID)
	if err != nil {
		return uuid.Nil, err
	}
	if bShopID != shopID {
		return uuid.Nil, ErrBookingNotFound
	}
	if !ownerCancelAllowed(BookingStatus(status)) {
		return uuid.Nil, ErrInvalidBookingStatus
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	qtx := sqlc.New(tx)

	if err := qtx.CancelBookingWithReason(ctx, sqlc.CancelBookingWithReasonParams{
		Reason: pgtype.Text{String: reason, Valid: true}, ID: bookingID,
	}); err != nil {
		return uuid.Nil, fmt.Errorf("cancel booking: %w", err)
	}
	if err := qtx.InsertBookingStatusLog(ctx, sqlc.InsertBookingStatusLogParams{
		BookingID: bookingID, Status: sqlc.BookingStatus(StatusCancelled), Note: reason,
	}); err != nil {
		return uuid.Nil, fmt.Errorf("log status: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, fmt.Errorf("commit tx: %w", err)
	}

	r.expirePendingReschedule(ctx, bookingID)
	return customerID, nil
}

// AssignTechnician sets the full set of technicians assigned to a confirmed
// or assigned booking, diffing against whoever is currently assigned:
// technicians newly included are added, technicians previously assigned but
// no longer included are removed — the caller notifies each side
// accordingly. isReassign reports whether the booking already had any
// technician assigned before this call (status was already "assigned"),
// regardless of which technicians changed — the caller uses it to label the
// action "assigned" vs "reassigned".
func (r *repository) AssignTechnician(ctx context.Context, bookingID, shopID uuid.UUID, technicianIDs []uuid.UUID) (detail *BookingDetail, addedTechnicianUserIDs, removedTechnicianUserIDs []uuid.UUID, isReassign bool, err error) {
	_, bShopID, _, status, _, err := r.getBookingParties(ctx, bookingID)
	if err != nil {
		return nil, nil, nil, false, err
	}
	if bShopID != shopID {
		return nil, nil, nil, false, ErrBookingNotFound
	}
	if status != string(StatusConfirmed) && status != string(StatusAssigned) {
		return nil, nil, nil, false, ErrInvalidBookingStatus
	}
	isReassign = status == string(StatusAssigned)

	q := sqlc.New(r.pool)

	// Verify every technician belongs to this shop and is active, resolving
	// their user IDs for notifications at the same time.
	techUserIDs := make(map[uuid.UUID]uuid.UUID, len(technicianIDs))
	for _, techID := range technicianIDs {
		userID, verr := q.GetActiveTechnicianUserID(ctx, sqlc.GetActiveTechnicianUserIDParams{
			ID: techID, ShopID: shopID,
		})
		if errors.Is(verr, pgx.ErrNoRows) {
			return nil, nil, nil, false, ErrTechnicianNotFound
		}
		if verr != nil {
			return nil, nil, nil, false, fmt.Errorf("verify technician: %w", verr)
		}
		techUserIDs[techID] = userID
	}

	// A technician with a conflicting task is still assignable here — the
	// shop owner is warned about the conflict in the technician picker
	// (frontend), not blocked at assignment time.
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, nil, nil, false, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	qtx := sqlc.New(tx)

	previousTechIDs, err := qtx.ListBookingAssignedTechnicianIDs(ctx, bookingID)
	if err != nil {
		return nil, nil, nil, false, fmt.Errorf("list previous technicians: %w", err)
	}

	newSet := make(map[uuid.UUID]bool, len(technicianIDs))
	for _, id := range technicianIDs {
		newSet[id] = true
	}
	prevSet := make(map[uuid.UUID]bool, len(previousTechIDs))
	for _, id := range previousTechIDs {
		prevSet[id] = true
	}

	var toRemove, toAdd []uuid.UUID
	for _, id := range previousTechIDs {
		if !newSet[id] {
			toRemove = append(toRemove, id)
		}
	}
	for _, id := range technicianIDs {
		if !prevSet[id] {
			toAdd = append(toAdd, id)
		}
	}

	for _, techID := range toRemove {
		userID, uerr := qtx.GetTechnicianUserID(ctx, techID)
		if uerr != nil {
			return nil, nil, nil, false, fmt.Errorf("resolve removed technician: %w", uerr)
		}
		removedTechnicianUserIDs = append(removedTechnicianUserIDs, userID)
		if err := qtx.DeleteBookingAssignmentForTechnician(ctx, sqlc.DeleteBookingAssignmentForTechnicianParams{
			BookingID: bookingID, TechnicianID: techID,
		}); err != nil {
			return nil, nil, nil, false, fmt.Errorf("remove assignment: %w", err)
		}
	}
	for _, techID := range toAdd {
		if err := qtx.InsertBookingAssignment(ctx, sqlc.InsertBookingAssignmentParams{
			BookingID: bookingID, TechnicianID: techID,
		}); err != nil {
			return nil, nil, nil, false, fmt.Errorf("insert assignment: %w", err)
		}
		addedTechnicianUserIDs = append(addedTechnicianUserIDs, techUserIDs[techID])
	}

	// Only touch status/log if the assigned set actually changed — a
	// resubmit of the exact same selection is a no-op.
	if len(toAdd) > 0 || len(toRemove) > 0 {
		if err := qtx.SetBookingStatus(ctx, sqlc.SetBookingStatusParams{
			Status: sqlc.BookingStatus(StatusAssigned), ID: bookingID,
		}); err != nil {
			return nil, nil, nil, false, fmt.Errorf("set assigned status: %w", err)
		}
		statusNote := "Technician assigned"
		if isReassign {
			statusNote = "Technician reassigned"
		}
		if err := qtx.InsertBookingStatusLog(ctx, sqlc.InsertBookingStatusLogParams{
			BookingID: bookingID, Status: sqlc.BookingStatus(StatusAssigned), Note: statusNote,
		}); err != nil {
			return nil, nil, nil, false, fmt.Errorf("log status: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, nil, nil, false, fmt.Errorf("commit tx: %w", err)
	}
	detail, err = r.GetBookingAsOwner(ctx, bookingID, shopID)
	if err != nil {
		return nil, nil, nil, false, err
	}
	return detail, addedTechnicianUserIDs, removedTechnicianUserIDs, isReassign, nil
}

// IsTechnicianUserActive reports whether the technician account for this
// user is currently active. A deactivated technician's session may still
// hold a valid access token (deactivation only blocks new logins), so every
// technician-task operation re-checks this rather than relying on login-time
// gating alone.
func (r *repository) IsTechnicianUserActive(ctx context.Context, technicianUserID uuid.UUID) (bool, error) {
	active, err := sqlc.New(r.pool).IsTechnicianActiveByUserID(ctx, technicianUserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check technician active: %w", err)
	}
	return active, nil
}

// GetTechnicianShopServiceMode returns the service_mode of the shop the
// technician belongs to, independent of whether they have any assigned
// tasks — used to render the correct on-site/in-store sections even for a
// technician with an empty task list.
func (r *repository) GetTechnicianShopServiceMode(ctx context.Context, technicianUserID uuid.UUID) (string, error) {
	serviceMode, err := sqlc.New(r.pool).GetTechnicianShopServiceMode(ctx, technicianUserID)
	if err != nil {
		return "", fmt.Errorf("get technician shop service mode: %w", err)
	}
	return serviceMode, nil
}

// ListTechnicianTasks returns all bookings assigned to the technician with the given user ID.
func (r *repository) ListTechnicianTasks(ctx context.Context, technicianUserID uuid.UUID) ([]TechnicianTaskInfo, error) {
	rows, err := sqlc.New(r.pool).ListTechnicianTasks(ctx, technicianUserID)
	if err != nil {
		return nil, fmt.Errorf("list technician tasks: %w", err)
	}
	tasks := make([]TechnicianTaskInfo, 0, len(rows))
	for _, row := range rows {
		serviceNames := row.ServiceNames
		if serviceNames == nil {
			serviceNames = []string{}
		}
		info := TechnicianTaskInfo{
			ID:                      row.ID,
			Code:                    row.Code,
			ShopName:                row.ShopName,
			ShopServiceMode:         row.ShopServiceMode,
			CustomerName:            row.CustomerName,
			CustomerProfileImageURL: row.CustomerProfileImageUrl,
			Type:                    BookingType(row.BType),
			Status:                  BookingStatus(row.BStatus),
			ScheduledTime:           row.ScheduledTime,
			TotalEstimatedDuration:  int(row.TotalEstimatedDuration),
			AddressLine:             row.AddressLine,
			ShopAddressLine:         row.ShopAddressLine,
			ServiceNames:            serviceNames,
			EstimatedMinTotal:       row.EstimatedMinTotal,
			EstimatedMaxTotal:       row.EstimatedMaxTotal,
			UpdatedAt:               row.UpdatedAt,
		}
		if row.InvoiceTotal >= 0 {
			invoiceTotal := row.InvoiceTotal
			info.InvoiceTotal = &invoiceTotal
		}
		if row.ActualDurationMinutes >= 0 {
			actualDurationMinutes := int(row.ActualDurationMinutes)
			info.ActualDurationMinutes = &actualDurationMinutes
		}
		if row.CompletedAtEpoch >= 0 {
			completedAt := time.Unix(row.CompletedAtEpoch, 0).UTC()
			info.CompletedAt = &completedAt
		}
		tasks = append(tasks, info)
	}
	return tasks, nil
}

// GetTechnicianTask returns the full detail for a single task assigned to the technician.
func (r *repository) GetTechnicianTask(ctx context.Context, taskID, technicianUserID uuid.UUID) (*TechnicianTaskDetail, error) {
	q := sqlc.New(r.pool)
	row, err := q.GetTechnicianTaskDetail(ctx, sqlc.GetTechnicianTaskDetailParams{
		BookingID: taskID, TechnicianUserID: technicianUserID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrBookingNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get technician task: %w", err)
	}
	d := &TechnicianTaskDetail{
		ID:                      row.ID,
		Code:                    row.Code,
		ShopName:                row.ShopName,
		CustomerName:            row.CustomerName,
		CustomerPhone:           row.CustomerPhone,
		CustomerProfileImageURL: row.CustomerProfileImageUrl,
		CustomerNote:            row.CustomerNote,
		Type:                    BookingType(row.BType),
		Status:                  BookingStatus(row.BStatus),
		ScheduledTime:           row.ScheduledTime,
		TotalEstimatedDuration:  int(row.TotalEstimatedDuration),
		AddressLine:             row.AddressLine,
		Lng:                     row.Longitude,
		Lat:                     row.Latitude,
		ShopAddressLine:         row.ShopAddressLine,
		ShopLng:                 row.ShopLongitude,
		ShopLat:                 row.ShopLatitude,
	}

	d.Services, err = r.fetchServices(ctx, taskID)
	if err != nil {
		return nil, err
	}
	d.Images, err = r.fetchImages(ctx, taskID)
	if err != nil {
		return nil, err
	}

	techRows, err := q.ListTaskAssignedTechnicians(ctx, taskID)
	if err != nil {
		return nil, fmt.Errorf("get assigned technicians: %w", err)
	}
	d.AssignedTechnicians = make([]AssignedTechnicianBrief, 0, len(techRows))
	for _, tr := range techRows {
		d.AssignedTechnicians = append(d.AssignedTechnicians, AssignedTechnicianBrief{
			ID:              tr.ID,
			UserID:          tr.UserID,
			FullName:        tr.FullName,
			Phone:           tr.PhoneNumber,
			ProfileImageURL: tr.ProfileImageUrl,
			IsActive:        tr.IsActive,
		})
	}

	logRows, err := q.ListBookingStatusLogs(ctx, taskID)
	if err != nil {
		return nil, fmt.Errorf("get status logs: %w", err)
	}
	d.StatusLogs = make([]BookingStatusLog, 0, len(logRows))
	for _, lr := range logRows {
		sl := BookingStatusLog{ID: lr.ID, Status: lr.Status, CreatedAt: lr.CreatedAt}
		if lr.Note.Valid {
			note := lr.Note.String
			sl.Note = &note
		}
		if lr.TechnicianName.Valid {
			name := lr.TechnicianName.String
			sl.TechnicianName = &name
		}
		if lr.TechnicianUserID.Valid {
			userID := uuid.UUID(lr.TechnicianUserID.Bytes)
			sl.TechnicianUserID = &userID
		}
		d.StatusLogs = append(d.StatusLogs, sl)
	}

	return d, nil
}

// AdvanceTechnicianTaskStatus validates and applies a technician-driven status transition.
func (r *repository) AdvanceTechnicianTaskStatus(ctx context.Context, taskID, technicianUserID uuid.UUID, newStatus BookingStatus) error {
	q := sqlc.New(r.pool)
	currentStatusStr, err := q.GetTechnicianTaskStatus(ctx, sqlc.GetTechnicianTaskStatusParams{
		BookingID: taskID, TechnicianUserID: technicianUserID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrBookingNotFound
	}
	if err != nil {
		return fmt.Errorf("get task status: %w", err)
	}

	allowed := map[BookingStatus][]BookingStatus{
		StatusAssigned:  {StatusOnTheWay, StatusArrived},
		StatusOnTheWay:  {StatusArrived},
		StatusArrived:   {StatusChecking},
		StatusChecking:  {StatusRepairing},
		StatusRepairing: {StatusCompleted},
	}
	valid := false
	for _, s := range allowed[BookingStatus(currentStatusStr)] {
		if s == newStatus {
			valid = true
			break
		}
	}
	if !valid {
		return ErrInvalidBookingStatus
	}

	// The shop must finalize pricing before repair work (and certainly
	// before completion) begins — these mirror the frontend's own gates,
	// enforced here too since the frontend can't be trusted as the only
	// checkpoint.
	if newStatus == StatusRepairing || newStatus == StatusCompleted {
		finalized, ferr := q.IsInvoiceFinalizedForBooking(ctx, taskID)
		if ferr != nil {
			return fmt.Errorf("check invoice finalized: %w", ferr)
		}
		if !finalized {
			return ErrInvoiceNotFinalized
		}
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	qtx := sqlc.New(tx)

	if err := qtx.SetBookingStatus(ctx, sqlc.SetBookingStatusParams{
		Status: sqlc.BookingStatus(newStatus), ID: taskID,
	}); err != nil {
		return fmt.Errorf("advance task status: %w", err)
	}
	if err := qtx.InsertBookingStatusLog(ctx, sqlc.InsertBookingStatusLogParams{
		BookingID: taskID, Status: sqlc.BookingStatus(newStatus), Note: "",
	}); err != nil {
		return fmt.Errorf("log status: %w", err)
	}

	if newStatus == StatusChecking {
		if err := qtx.InsertRepairReportIfNotExists(ctx, taskID); err != nil {
			return fmt.Errorf("create repair report: %w", err)
		}
		if err := autoCreateInvoice(ctx, qtx, taskID); err != nil {
			return fmt.Errorf("create invoice: %w", err)
		}
	}

	return tx.Commit(ctx)
}

func autoCreateInvoice(ctx context.Context, q *sqlc.Queries, bookingID uuid.UUID) error {
	code, err := generateCode("INV")
	if err != nil {
		return err
	}
	invoiceID, err := q.InsertInvoiceIfNotExists(ctx, sqlc.InsertInvoiceIfNotExistsParams{
		Code: code, BookingID: bookingID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}

	if err := q.InsertInvoiceItemsFromBookingServices(ctx, sqlc.InsertInvoiceItemsFromBookingServicesParams{
		InvoiceID: invoiceID, BookingID: bookingID,
	}); err != nil {
		return err
	}

	return q.RecalculateInvoiceTotals(ctx, invoiceID)
}

// RescheduleDirectly updates scheduled_time for a pending booking (no
// approval needed) and logs it as an already-approved reschedule_requests
// row for audit history. Returns the shop owner's user ID so the caller can
// notify them, since this bypasses them entirely.
func (r *repository) RescheduleDirectly(ctx context.Context, bookingID, customerID uuid.UUID, newTime time.Time) (uuid.UUID, error) {
	_, shopID, ownerUserID, status, bookingType, err := r.getBookingParties(ctx, bookingID)
	if err != nil {
		return uuid.Nil, err
	}
	q := sqlc.New(r.pool)
	actualCustomer, err := q.GetBookingCustomerID(ctx, bookingID)
	if err != nil {
		return uuid.Nil, ErrBookingNotFound
	}
	if actualCustomer != customerID {
		return uuid.Nil, ErrForbidden
	}
	if status != string(StatusPending) {
		return uuid.Nil, ErrRescheduleNotAllowed
	}

	// An owner may have already proposed a reschedule on this still-pending
	// booking instead of rejecting it outright — that must be resolved
	// (approved/rejected) before the customer can reschedule directly, so
	// the two proposals can't race each other.
	hasPending, err := q.CheckPendingRescheduleExists(ctx, bookingID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("check pending reschedule: %w", err)
	}
	if hasPending {
		return uuid.Nil, ErrPendingRescheduleExists
	}

	// A no-approval-needed direct reschedule must not let the customer land
	// this booking on the same shop+time+type as another of their own active
	// bookings — that's the same duplicate-slot outcome CheckDuplicateBookingRequest
	// blocks at creation, just reached via reschedule instead.
	isDuplicate, err := q.CheckDuplicateBookingRequest(ctx, sqlc.CheckDuplicateBookingRequestParams{
		CustomerID: customerID, ShopID: shopID, ScheduledTime: newTime,
		Type: sqlc.BookingType(bookingType), ExcludeBookingID: bookingID,
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("check duplicate booking: %w", err)
	}
	if isDuplicate {
		return uuid.Nil, ErrDuplicateBookingRequest
	}

	// Re-verify availability at the new time.
	sched, err := q.GetBookingScheduleInfo(ctx, bookingID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("get booking data: %w", err)
	}
	available, err := r.checkSlotAvailableQ(ctx, q, sched.ShopID, newTime, int(sched.TotalEstimatedDuration), bookingID)
	if err != nil {
		return uuid.Nil, err
	}
	if !available {
		return uuid.Nil, ErrSlotUnavailable
	}

	if err := q.UpdateBookingScheduledTime(ctx, sqlc.UpdateBookingScheduledTimeParams{
		ScheduledTime: newTime, ID: bookingID,
	}); err != nil {
		return uuid.Nil, fmt.Errorf("reschedule booking: %w", err)
	}
	if err := q.InsertResolvedRescheduleRequest(ctx, sqlc.InsertResolvedRescheduleRequestParams{
		BookingID: bookingID, RequesterID: customerID, ProposedTime: newTime,
	}); err != nil {
		return uuid.Nil, fmt.Errorf("log reschedule: %w", err)
	}
	return ownerUserID, nil
}

// CreateRescheduleRequest inserts a new reschedule_request record.
// isOwnerRequester selects which eligibility window applies: owners may
// propose a reschedule any time up to "checking" (including while still
// pending, as an alternative to rejecting outright); customers may only
// request one post-confirmation, up to the technician starting the job.
func (r *repository) CreateRescheduleRequest(ctx context.Context, bookingID, requesterID, responderID uuid.UUID, proposedTime time.Time, reason string, isOwnerRequester bool) (*RescheduleInfo, error) {
	_, _, _, status, bookingType, err := r.getBookingParties(ctx, bookingID)
	if err != nil {
		return nil, err
	}
	allowed := customerRescheduleAllowed(BookingStatus(status), BookingType(bookingType))
	if isOwnerRequester {
		allowed = ownerRescheduleAllowed(BookingStatus(status))
	}
	if !allowed {
		return nil, ErrRescheduleNotAllowed
	}

	q := sqlc.New(r.pool)

	// Enforce only one pending request per booking.
	hasPending, err := q.CheckPendingRescheduleExists(ctx, bookingID)
	if err != nil {
		return nil, fmt.Errorf("check pending reschedule: %w", err)
	}
	if hasPending {
		return nil, ErrPendingRescheduleExists
	}

	// Customers must propose a time a technician can actually cover. Owners
	// may override this — they can see reasons to accept or move to a given
	// time that the system can't (e.g. a regular/walk-in customer) — so this
	// check only applies to the customer-initiated path.
	if !isOwnerRequester {
		sched, err := q.GetBookingScheduleInfo(ctx, bookingID)
		if err != nil {
			return nil, fmt.Errorf("get booking data: %w", err)
		}
		available, err := r.checkSlotAvailableQ(ctx, q, sched.ShopID, proposedTime, int(sched.TotalEstimatedDuration), bookingID)
		if err != nil {
			return nil, err
		}
		if !available {
			return nil, ErrSlotUnavailable
		}
	}

	row, err := q.InsertRescheduleRequest(ctx, sqlc.InsertRescheduleRequestParams{
		BookingID:    bookingID,
		RequesterID:  requesterID,
		ResponderID:  pgtype.UUID{Bytes: responderID, Valid: true},
		ProposedTime: proposedTime,
		Reason:       reason,
	})
	if err != nil {
		return nil, fmt.Errorf("create reschedule request: %w", err)
	}

	info := &RescheduleInfo{
		ID:           row.ID,
		BookingID:    row.BookingID,
		RequesterID:  row.RequesterID,
		ResponderID:  responderID,
		ProposedTime: row.ProposedTime,
		Reason:       row.Reason,
		Status:       row.Status,
		RequestedAt:  row.RequestedAt,
	}

	// Populate requester name.
	if reqName, err := q.GetUserFullName(ctx, requesterID); err == nil {
		info.RequesterName = reqName
	}

	return info, nil
}

// GetRescheduleRequestForRespond fetches a pending reschedule request and
// validates that the caller is the designated responder.
func (r *repository) GetRescheduleRequestForRespond(ctx context.Context, requestID, responderID uuid.UUID) (bookingID uuid.UUID, requesterID uuid.UUID, proposedTime time.Time, status string, err error) {
	row, qerr := sqlc.New(r.pool).GetRescheduleRequestForRespond(ctx, requestID)
	if errors.Is(qerr, pgx.ErrNoRows) {
		err = ErrRescheduleRequestNotFound
		return
	}
	if qerr != nil {
		err = fmt.Errorf("get reschedule request: %w", qerr)
		return
	}
	if row.Status != "pending" {
		err = ErrRescheduleAlreadyResponded
		return
	}
	if !row.ResponderID.Valid || uuid.UUID(row.ResponderID.Bytes) != responderID {
		err = ErrNotRescheduleResponder
		return
	}
	return row.BookingID, row.RequesterID, row.ProposedTime, row.Status, nil
}

// ApproveRescheduleRequest approves the request, updates booking time, and
// unassigns the technician if they are no longer available at the new time.
func (r *repository) ApproveRescheduleRequest(ctx context.Context, requestID, responderID, bookingID uuid.UUID, proposedTime time.Time) (uuid.UUID, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	qtx := sqlc.New(tx)

	sched, err := qtx.GetBookingScheduleInfo(ctx, bookingID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("get booking: %w", err)
	}

	// Update booking scheduled_time.
	if err := qtx.UpdateBookingScheduledTime(ctx, sqlc.UpdateBookingScheduledTimeParams{
		ScheduledTime: proposedTime, ID: bookingID,
	}); err != nil {
		return uuid.Nil, fmt.Errorf("update scheduled_time: %w", err)
	}

	// If assigned, drop any technician no longer free at the new time, and
	// fall back to "confirmed" if that empties out the assignment entirely.
	if sched.Status == string(StatusAssigned) {
		assignedTechIDs, techErr := qtx.ListBookingAssignedTechnicianIDs(ctx, bookingID)
		if techErr != nil {
			return uuid.Nil, fmt.Errorf("list assigned technicians: %w", techErr)
		}
		remaining := len(assignedTechIDs)
		for _, techID := range assignedTechIDs {
			ok, err := r.checkTechnicianAvailableQ(ctx, qtx, techID, proposedTime, int(sched.TotalEstimatedDuration), bookingID)
			if err != nil {
				return uuid.Nil, err
			}
			if !ok {
				if err := qtx.DeleteBookingAssignmentForTechnician(ctx, sqlc.DeleteBookingAssignmentForTechnicianParams{
					BookingID: bookingID, TechnicianID: techID,
				}); err != nil {
					return uuid.Nil, fmt.Errorf("remove assignment: %w", err)
				}
				remaining--
			}
		}
		if remaining == 0 && len(assignedTechIDs) > 0 {
			if err := qtx.SetBookingStatus(ctx, sqlc.SetBookingStatusParams{
				Status: sqlc.BookingStatus(StatusConfirmed), ID: bookingID,
			}); err != nil {
				return uuid.Nil, fmt.Errorf("reset to confirmed: %w", err)
			}
		}
	}

	// Mark the request approved.
	requesterID, err := qtx.UpdateRescheduleRequestApproved(ctx, sqlc.UpdateRescheduleRequestApprovedParams{
		ResponderID: pgtype.UUID{Bytes: responderID, Valid: true}, ID: requestID,
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("approve request: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, fmt.Errorf("commit tx: %w", err)
	}
	return requesterID, nil
}

// RejectRescheduleRequest rejects the request.
func (r *repository) RejectRescheduleRequest(ctx context.Context, requestID, responderID uuid.UUID, reason string) (uuid.UUID, error) {
	requesterID, err := sqlc.New(r.pool).UpdateRescheduleRequestRejected(ctx, sqlc.UpdateRescheduleRequestRejectedParams{
		Reason:      reason,
		ResponderID: pgtype.UUID{Bytes: responderID, Valid: true},
		ID:          requestID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrRescheduleRequestNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("reject request: %w", err)
	}
	return requesterID, nil
}

// GetShopRepairReport returns the repair report for a booking belonging to the given shop.
func (r *repository) GetShopRepairReport(ctx context.Context, bookingID, shopID uuid.UUID) (*BookingRepairReport, error) {
	var exists bool
	if err := r.pool.QueryRow(ctx,
		"SELECT EXISTS(SELECT 1 FROM bookings WHERE id = $1 AND shop_id = $2)",
		bookingID, shopID,
	).Scan(&exists); err != nil {
		return nil, fmt.Errorf("verify booking: %w", err)
	}
	if !exists {
		return nil, ErrBookingNotFound
	}

	var rr BookingRepairReport
	var reportID uuid.UUID
	var summary pgtype.Text
	err := r.pool.QueryRow(ctx,
		"SELECT id, summary FROM repair_reports WHERE booking_id = $1",
		bookingID,
	).Scan(&reportID, &summary)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRepairReportNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get repair report: %w", err)
	}
	if summary.Valid {
		rr.Summary = &summary.String
	}

	rows, err := r.pool.Query(ctx,
		"SELECT id, booking_service_id, image_url FROM repair_report_images WHERE repair_report_id = $1 ORDER BY uploaded_at ASC, id ASC",
		reportID,
	)
	if err != nil {
		return nil, fmt.Errorf("query report images: %w", err)
	}
	defer rows.Close()

	rr.Images = []BookingReportImage{}
	for rows.Next() {
		var img BookingReportImage
		if err := rows.Scan(&img.ID, &img.BookingServiceID, &img.ImageURL); err != nil {
			return nil, fmt.Errorf("scan report image: %w", err)
		}
		rr.Images = append(rr.Images, img)
	}
	return &rr, rows.Err()
}

// GetCustomerRepairReport returns the repair report for a booking the customer owns.
func (r *repository) GetCustomerRepairReport(ctx context.Context, bookingID, customerID uuid.UUID) (*BookingRepairReport, error) {
	var exists bool
	if err := r.pool.QueryRow(ctx,
		"SELECT EXISTS(SELECT 1 FROM bookings WHERE id = $1 AND customer_id = $2)",
		bookingID, customerID,
	).Scan(&exists); err != nil {
		return nil, fmt.Errorf("verify booking: %w", err)
	}
	if !exists {
		return nil, ErrBookingNotFound
	}

	var rr BookingRepairReport
	var reportID uuid.UUID
	var summary pgtype.Text
	err := r.pool.QueryRow(ctx,
		"SELECT id, summary FROM repair_reports WHERE booking_id = $1",
		bookingID,
	).Scan(&reportID, &summary)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRepairReportNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get repair report: %w", err)
	}
	if summary.Valid {
		rr.Summary = &summary.String
	}

	rows, err := r.pool.Query(ctx,
		"SELECT id, booking_service_id, image_url FROM repair_report_images WHERE repair_report_id = $1 ORDER BY uploaded_at ASC, id ASC",
		reportID,
	)
	if err != nil {
		return nil, fmt.Errorf("query report images: %w", err)
	}
	defer rows.Close()

	rr.Images = []BookingReportImage{}
	for rows.Next() {
		var img BookingReportImage
		if err := rows.Scan(&img.ID, &img.BookingServiceID, &img.ImageURL); err != nil {
			return nil, fmt.Errorf("scan report image: %w", err)
		}
		rr.Images = append(rr.Images, img)
	}
	return &rr, rows.Err()
}

func (r *repository) GetInvoiceForEmail(ctx context.Context, bookingID uuid.UUID) (*emailInvoice, error) {
	var inv emailInvoice
	var invoiceID uuid.UUID
	err := r.pool.QueryRow(ctx, `
		SELECT id, code, subtotal::text, discount::text, total::text
		FROM invoices WHERE booking_id = $1
	`, bookingID).Scan(&invoiceID, &inv.Code, &inv.Subtotal, &inv.Discount, &inv.Total)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get invoice for email: %w", err)
	}
	rows, err := r.pool.Query(ctx, `
		SELECT ii.name, ii.quantity, ii.unit_price::text,
		       COALESCE(bs.status = 'cancelled', false) AS is_cancelled
		FROM invoice_items ii
		LEFT JOIN booking_services bs ON bs.id = ii.booking_service_id
		WHERE ii.invoice_id = $1
		ORDER BY ii.sort_order, ii.created_at
	`, invoiceID)
	if err != nil {
		return nil, fmt.Errorf("get invoice items for email: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var it emailInvoiceItem
		if err := rows.Scan(&it.Name, &it.Quantity, &it.UnitPrice, &it.IsCancelled); err != nil {
			return nil, fmt.Errorf("scan invoice item: %w", err)
		}
		inv.Items = append(inv.Items, it)
	}
	return &inv, rows.Err()
}

func (r *repository) GetAssignedTechnicianUserIDs(ctx context.Context, bookingID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT t.user_id
		FROM booking_assignments ba
		JOIN technicians t ON t.id = ba.technician_id
		WHERE ba.booking_id = $1
	`, bookingID)
	if err != nil {
		return nil, fmt.Errorf("get assigned technician user ids: %w", err)
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan technician user id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// GetVerifiedTechnicianEmails returns the email addresses of whichever users
// in technicianUserIDs have a non-empty, verified email on file — technician
// notification emails are opt-in-by-verification, unlike customer/owner
// emails which are always sent to whatever address is on the account.
func (r *repository) GetVerifiedTechnicianEmails(ctx context.Context, technicianUserIDs []uuid.UUID) ([]string, error) {
	if len(technicianUserIDs) == 0 {
		return nil, nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT email FROM users
		WHERE id = ANY($1) AND email IS NOT NULL AND email <> '' AND is_email_verified = true
	`, technicianUserIDs)
	if err != nil {
		return nil, fmt.Errorf("get verified technician emails: %w", err)
	}
	defer rows.Close()
	var emails []string
	for rows.Next() {
		var email string
		if err := rows.Scan(&email); err != nil {
			return nil, fmt.Errorf("scan technician email: %w", err)
		}
		emails = append(emails, email)
	}
	return emails, rows.Err()
}
