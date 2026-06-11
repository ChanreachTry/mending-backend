package booking

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository interface {
	GetAvailableSlots(ctx context.Context, shopID uuid.UUID, date time.Time, durationMins int) ([]time.Time, error)
	GetServicesForShop(ctx context.Context, shopID uuid.UUID, serviceIDs []uuid.UUID) ([]shopService, error)
	CreateBooking(ctx context.Context, input CreateBookingInput, services []shopService) (*BookingDetail, uuid.UUID, error)
	GetBookingAsCustomer(ctx context.Context, bookingID, customerID uuid.UUID) (*BookingDetail, error)
	GetBookingAsOwner(ctx context.Context, bookingID, shopID uuid.UUID) (*BookingDetail, error)
	ListCustomerBookings(ctx context.Context, customerID uuid.UUID, f BookingFilter) ([]BookingInfo, int64, error)
	ListShopBookings(ctx context.Context, shopID uuid.UUID, f BookingFilter) ([]BookingInfo, int64, error)
	GetOwnerShopID(ctx context.Context, ownerID uuid.UUID) (shopID uuid.UUID, status string, hasShop bool, err error)
	GetShopOwnerUserID(ctx context.Context, shopID uuid.UUID) (uuid.UUID, error)
	ConfirmBooking(ctx context.Context, bookingID, shopID uuid.UUID) (customerID uuid.UUID, err error)
	RejectBooking(ctx context.Context, bookingID, shopID uuid.UUID, reason string) (customerID uuid.UUID, err error)
	CancelBookingAsCustomer(ctx context.Context, bookingID, customerID uuid.UUID, reason string) (ownerUserID uuid.UUID, err error)
	CancelBookingAsOwner(ctx context.Context, bookingID, shopID uuid.UUID, reason string) (customerID uuid.UUID, err error)
	AssignTechnician(ctx context.Context, bookingID, shopID, techID uuid.UUID) (*BookingDetail, error)
	RescheduleDirectly(ctx context.Context, bookingID, customerID uuid.UUID, newTime time.Time) error
	CreateRescheduleRequest(ctx context.Context, bookingID, requesterID, responderID uuid.UUID, proposedTime time.Time, reason string) (*RescheduleInfo, error)
	GetRescheduleRequestForRespond(ctx context.Context, requestID, responderID uuid.UUID) (bookingID uuid.UUID, requesterID uuid.UUID, proposedTime time.Time, status string, err error)
	ApproveRescheduleRequest(ctx context.Context, requestID, responderID, bookingID uuid.UUID, proposedTime time.Time) (requesterID uuid.UUID, err error)
	RejectRescheduleRequest(ctx context.Context, requestID, responderID uuid.UUID, reason string) (requesterID uuid.UUID, err error)
}

// shopService is an internal struct holding service data fetched from the DB
// for snapshotting into booking_services.
type shopService struct {
	id                uuid.UUID
	name              string
	pricingMode       string
	minPrice          string
	maxPrice          *string
	serviceType       string
	estimatedDuration int
}

// rowQuerier is satisfied by both *pgxpool.Pool and pgx.Tx.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

type repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return &repository{pool: pool}
}

// GetOwnerShopID resolves the shopID and approval status for a shop owner.
func (r *repository) GetOwnerShopID(ctx context.Context, ownerID uuid.UUID) (uuid.UUID, string, bool, error) {
	var shopID uuid.UUID
	var status string
	err := r.pool.QueryRow(ctx,
		"SELECT id, status::text FROM shops WHERE owner_id = $1", ownerID,
	).Scan(&shopID, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, "", false, nil
	}
	if err != nil {
		return uuid.Nil, "", false, fmt.Errorf("get owner shop: %w", err)
	}
	return shopID, status, true, nil
}

// GetShopOwnerUserID returns the owner's user ID for a given shop ID.
func (r *repository) GetShopOwnerUserID(ctx context.Context, shopID uuid.UUID) (uuid.UUID, error) {
	var ownerID uuid.UUID
	err := r.pool.QueryRow(ctx, "SELECT owner_id FROM shops WHERE id = $1", shopID).Scan(&ownerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrShopNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("get shop owner: %w", err)
	}
	return ownerID, nil
}

// GetAvailableSlots returns 30-minute time slots where at least one technician
// is available for the given duration on the requested date (UTC).
func (r *repository) GetAvailableSlots(ctx context.Context, shopID uuid.UUID, date time.Time, durationMins int) ([]time.Time, error) {
	dow := int(date.Weekday()) // 0=Sun … 6=Sat — matches DB constraint

	// 1. Shop operating hours for this day.
	var openTime, closeTime pgtype.Time
	var isClosed bool
	err := r.pool.QueryRow(ctx, `
		SELECT COALESCE(open_time, '00:00'::time),
		       COALESCE(close_time, '00:00'::time),
		       is_closed
		FROM shop_operating_hours
		WHERE shop_id = $1 AND day_of_week = $2
	`, shopID, dow).Scan(&openTime, &closeTime, &isClosed)
	if errors.Is(err, pgx.ErrNoRows) || isClosed {
		return nil, nil // shop closed or no hours configured
	}
	if err != nil {
		return nil, fmt.Errorf("get shop hours: %w", err)
	}

	// 2. Active technician schedules for this shop on this day.
	type techSched struct {
		id       uuid.UUID
		startMin int
		endMin   int
	}
	rows, err := r.pool.Query(ctx, `
		SELECT t.id, ts.start_time, ts.end_time
		FROM technicians t
		JOIN technician_schedules ts ON ts.technician_id = t.id
		WHERE t.shop_id = $1
		  AND t.is_active = true
		  AND ts.day_of_week = $2
		  AND ts.is_off = false
		ORDER BY t.id
	`, shopID, dow)
	if err != nil {
		return nil, fmt.Errorf("get technician schedules: %w", err)
	}
	defer rows.Close()

	var schedules []techSched
	for rows.Next() {
		var s techSched
		var start, end pgtype.Time
		if err := rows.Scan(&s.id, &start, &end); err != nil {
			return nil, fmt.Errorf("scan tech schedule: %w", err)
		}
		s.startMin = int(start.Microseconds / 1_000_000 / 60)
		s.endMin = int(end.Microseconds / 1_000_000 / 60)
		schedules = append(schedules, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate tech schedules: %w", err)
	}
	if len(schedules) == 0 {
		return nil, nil // no active technicians with schedules on this day
	}

	// 3. Busy windows for all technicians of this shop on this date.
	dateStart := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
	dateEnd := dateStart.Add(24 * time.Hour)

	type busyWindow struct {
		techID uuid.UUID
		from   time.Time
		to     time.Time
	}
	rows2, err := r.pool.Query(ctx, `
		SELECT ba.technician_id,
		       b.scheduled_time,
		       b.scheduled_time + (b.total_estimated_duration * INTERVAL '1 minute')
		FROM booking_assignments ba
		JOIN bookings b ON b.id = ba.booking_id
		JOIN technicians t ON t.id = ba.technician_id
		WHERE t.shop_id = $1
		  AND b.status IN ('confirmed', 'assigned', 'on_the_way', 'arrived', 'checking', 'repairing')
		  AND b.scheduled_time < $3
		  AND b.scheduled_time + (b.total_estimated_duration * INTERVAL '1 minute') > $2
	`, shopID, dateStart, dateEnd)
	if err != nil {
		return nil, fmt.Errorf("get busy windows: %w", err)
	}
	defer rows2.Close()

	busyByTech := make(map[uuid.UUID][]busyWindow)
	for rows2.Next() {
		var bw busyWindow
		if err := rows2.Scan(&bw.techID, &bw.from, &bw.to); err != nil {
			return nil, fmt.Errorf("scan busy window: %w", err)
		}
		busyByTech[bw.techID] = append(busyByTech[bw.techID], bw)
	}
	if err := rows2.Err(); err != nil {
		return nil, fmt.Errorf("iterate busy windows: %w", err)
	}

	// 4. Generate 30-min slots and keep only those with at least one free technician.
	shopOpenMin := int(openTime.Microseconds / 1_000_000 / 60)
	shopCloseMin := int(closeTime.Microseconds / 1_000_000 / 60)
	minBookingTime := time.Now().UTC().Add(time.Hour) // must be at least 1h in future

	var slots []time.Time
	for slotMin := shopOpenMin; slotMin+durationMins <= shopCloseMin; slotMin += 30 {
		slotStart := dateStart.Add(time.Duration(slotMin) * time.Minute)
		slotEnd := slotStart.Add(time.Duration(durationMins) * time.Minute)

		if slotStart.Before(minBookingTime) {
			continue
		}

		for _, ts := range schedules {
			if slotMin < ts.startMin || slotMin+durationMins > ts.endMin {
				continue // technician's hours don't cover the full slot
			}
			busy := false
			for _, bw := range busyByTech[ts.id] {
				if slotStart.Before(bw.to) && slotEnd.After(bw.from) {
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
// is free for the given scheduled_time and duration.
func (r *repository) checkSlotAvailable(ctx context.Context, shopID uuid.UUID, scheduledTime time.Time, durationMins int) (bool, error) {
	return r.checkSlotAvailableQ(ctx, r.pool, shopID, scheduledTime, durationMins)
}

func (r *repository) checkSlotAvailableQ(ctx context.Context, q rowQuerier, shopID uuid.UUID, scheduledTime time.Time, durationMins int) (bool, error) {
	var available bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1
			FROM technicians t
			JOIN technician_schedules ts ON ts.technician_id = t.id
			WHERE t.shop_id = $1
			  AND t.is_active = true
			  AND ts.day_of_week = EXTRACT(DOW FROM $2::timestamptz)::smallint
			  AND ts.start_time <= $2::time
			  AND ts.end_time >= ($2 + ($3 * INTERVAL '1 minute'))::time
			  AND NOT EXISTS (
				SELECT 1
				FROM booking_assignments ba
				JOIN bookings b ON b.id = ba.booking_id
				WHERE ba.technician_id = t.id
				  AND b.shop_id = $1
				  AND b.status IN ('confirmed', 'assigned', 'on_the_way', 'arrived', 'checking', 'repairing')
				  AND b.scheduled_time < $2 + ($3 * INTERVAL '1 minute')
				  AND b.scheduled_time + (b.total_estimated_duration * INTERVAL '1 minute') > $2
			  )
		)
	`, shopID, scheduledTime, durationMins).Scan(&available)
	if err != nil {
		return false, fmt.Errorf("check slot available: %w", err)
	}
	return available, nil
}

// checkTechnicianAvailableQ checks if a specific technician is free at
// scheduledTime for durationMins, excluding the given bookingID from conflict
// checks (pass uuid.Nil when no exclusion needed).
func (r *repository) checkTechnicianAvailableQ(ctx context.Context, q rowQuerier, techID uuid.UUID, scheduledTime time.Time, durationMins int, excludeBookingID uuid.UUID) (bool, error) {
	var available bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1
			FROM technicians t
			JOIN technician_schedules ts ON ts.technician_id = t.id
			WHERE t.id = $1
			  AND t.is_active = true
			  AND ts.day_of_week = EXTRACT(DOW FROM $2::timestamptz)::smallint
			  AND ts.start_time <= $2::time
			  AND ts.end_time >= ($2 + ($3 * INTERVAL '1 minute'))::time
			  AND NOT EXISTS (
				SELECT 1
				FROM booking_assignments ba
				JOIN bookings b ON b.id = ba.booking_id
				WHERE ba.technician_id = t.id
				  AND b.id != $4
				  AND b.status IN ('confirmed', 'assigned', 'on_the_way', 'arrived', 'checking', 'repairing')
				  AND b.scheduled_time < $2 + ($3 * INTERVAL '1 minute')
				  AND b.scheduled_time + (b.total_estimated_duration * INTERVAL '1 minute') > $2
			  )
		)
	`, techID, scheduledTime, durationMins, excludeBookingID).Scan(&available)
	if err != nil {
		return false, fmt.Errorf("check technician available: %w", err)
	}
	return available, nil
}

// GetServicesForShop fetches and validates that all requested service IDs
// belong to the shop and are active.
func (r *repository) GetServicesForShop(ctx context.Context, shopID uuid.UUID, serviceIDs []uuid.UUID) ([]shopService, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, name, pricing_mode::text, min_price::text,
		       max_price::text, service_type::text, estimated_duration
		FROM services
		WHERE id = ANY($1) AND shop_id = $2 AND is_active = true
	`, serviceIDs, shopID)
	if err != nil {
		return nil, fmt.Errorf("get services: %w", err)
	}
	defer rows.Close()

	var svcs []shopService
	for rows.Next() {
		var s shopService
		var maxPrice pgtype.Text
		if err := rows.Scan(&s.id, &s.name, &s.pricingMode, &s.minPrice,
			&maxPrice, &s.serviceType, &s.estimatedDuration); err != nil {
			return nil, fmt.Errorf("scan service: %w", err)
		}
		if maxPrice.Valid {
			s.maxPrice = &maxPrice.String
		}
		svcs = append(svcs, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate services: %w", err)
	}
	return svcs, nil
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

	// Verify slot is still available before inserting.
	available, err := r.checkSlotAvailable(ctx, input.ShopID, input.ScheduledTime, totalDuration)
	if err != nil {
		return nil, uuid.Nil, err
	}
	if !available {
		return nil, uuid.Nil, ErrSlotUnavailable
	}

	// Fetch shop owner ID for the service-layer notification.
	var ownerUserID uuid.UUID
	if err := r.pool.QueryRow(ctx,
		"SELECT owner_id FROM shops WHERE id = $1", input.ShopID,
	).Scan(&ownerUserID); err != nil {
		return nil, uuid.Nil, fmt.Errorf("get shop owner: %w", err)
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	var bookingID uuid.UUID
	var bookingCode string

	if input.Type == TypeOnSite {
		err = tx.QueryRow(ctx, `
			INSERT INTO bookings
				(customer_id, shop_id, type, scheduled_time, total_estimated_duration,
				 address_line, location)
			VALUES ($1, $2, $3::booking_type, $4, $5, $6,
			        ST_SetSRID(ST_MakePoint($7::float8, $8::float8), 4326))
			RETURNING id, code
		`, input.CustomerID, input.ShopID, string(input.Type), input.ScheduledTime,
			totalDuration, input.AddressLine, input.Longitude, input.Latitude,
		).Scan(&bookingID, &bookingCode)
	} else {
		err = tx.QueryRow(ctx, `
			INSERT INTO bookings
				(customer_id, shop_id, type, scheduled_time, total_estimated_duration)
			VALUES ($1, $2, $3::booking_type, $4, $5)
			RETURNING id, code
		`, input.CustomerID, input.ShopID, string(input.Type), input.ScheduledTime,
			totalDuration,
		).Scan(&bookingID, &bookingCode)
	}
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("insert booking: %w", err)
	}

	for _, si := range input.Services {
		s := svcMap[si.ServiceID]
		var maxPriceParam pgtype.Text
		if s.maxPrice != nil {
			maxPriceParam = pgtype.Text{String: *s.maxPrice, Valid: true}
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO booking_services
				(booking_id, service_id, service_name, pricing_mode, min_price, max_price,
				 service_type, quantity, estimated_duration, customer_note)
			VALUES ($1, $2, $3, $4::pricing_mode, $5::numeric, $6::numeric,
			        $7::service_type, $8, $9, NULLIF($10, ''))
		`, bookingID, si.ServiceID, s.name, s.pricingMode, s.minPrice, maxPriceParam,
			s.serviceType, si.Quantity, s.estimatedDuration, si.CustomerNote,
		); err != nil {
			return nil, uuid.Nil, fmt.Errorf("insert booking service: %w", err)
		}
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
	return r.fetchDetail(ctx, "b.customer_id", bookingID, customerID)
}

// GetBookingAsOwner fetches a booking detail, ensuring the booking belongs to the owner's shop.
func (r *repository) GetBookingAsOwner(ctx context.Context, bookingID, shopID uuid.UUID) (*BookingDetail, error) {
	return r.fetchDetail(ctx, "b.shop_id", bookingID, shopID)
}

func (r *repository) fetchDetail(ctx context.Context, ownerField string, id1, id2 uuid.UUID) (*BookingDetail, error) {
	query := fmt.Sprintf(`
		SELECT b.id, b.code, b.shop_id, s.name,
		       b.customer_id, u.full_name,
		       b.type::text, b.status::text,
		       b.scheduled_time, b.total_estimated_duration,
		       COALESCE(b.address_line, ''),
		       COALESCE(b.cancellation_reason, ''),
		       b.created_at, b.updated_at
		FROM bookings b
		JOIN shops s ON s.id = b.shop_id
		JOIN users u ON u.id = b.customer_id
		WHERE b.id = $1 AND %s = $2
	`, ownerField)

	var d BookingDetail
	var bType, bStatus string
	err := r.pool.QueryRow(ctx, query, id1, id2).Scan(
		&d.ID, &d.Code, &d.ShopID, &d.ShopName,
		&d.CustomerID, &d.CustomerName,
		&bType, &bStatus,
		&d.ScheduledTime, &d.TotalEstimatedDuration,
		&d.AddressLine, &d.CancellationReason,
		&d.CreatedAt, &d.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrBookingNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get booking: %w", err)
	}
	d.Type = BookingType(bType)
	d.Status = BookingStatus(bStatus)

	d.Services, err = r.fetchServices(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	d.AssignedTechnician, err = r.fetchAssignedTechnician(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func (r *repository) fetchServices(ctx context.Context, bookingID uuid.UUID) ([]ServiceDetail, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT bs.id, bs.service_id, bs.service_name,
		       bs.pricing_mode::text, bs.min_price::text, bs.max_price::text,
		       bs.service_type::text, bs.quantity, bs.estimated_duration,
		       COALESCE(bs.customer_note, ''), bs.status::text
		FROM booking_services bs
		WHERE bs.booking_id = $1
		ORDER BY bs.added_at
	`, bookingID)
	if err != nil {
		return nil, fmt.Errorf("query booking services: %w", err)
	}
	defer rows.Close()

	svcs := []ServiceDetail{}
	for rows.Next() {
		var sd ServiceDetail
		var svcID pgtype.Text
		var maxPrice pgtype.Text
		if err := rows.Scan(
			&sd.ID, &svcID, &sd.ServiceName,
			&sd.PricingMode, &sd.MinPrice, &maxPrice,
			&sd.ServiceType, &sd.Quantity, &sd.EstimatedDuration,
			&sd.CustomerNote, &sd.Status,
		); err != nil {
			return nil, fmt.Errorf("scan booking service: %w", err)
		}
		if svcID.Valid {
			id, _ := uuid.Parse(svcID.String)
			sd.ServiceID = &id
		}
		if maxPrice.Valid {
			s := maxPrice.String
			sd.MaxPrice = &s
		}
		svcs = append(svcs, sd)
	}
	return svcs, rows.Err()
}

func (r *repository) fetchAssignedTechnician(ctx context.Context, bookingID uuid.UUID) (*TechnicianBrief, error) {
	var tb TechnicianBrief
	var phone pgtype.Text
	err := r.pool.QueryRow(ctx, `
		SELECT t.id, u.full_name, u.phone_number
		FROM booking_assignments ba
		JOIN technicians t ON t.id = ba.technician_id
		JOIN users u ON u.id = t.user_id
		WHERE ba.booking_id = $1
		ORDER BY ba.assigned_at DESC
		LIMIT 1
	`, bookingID).Scan(&tb.ID, &tb.FullName, &phone)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("fetch assigned technician: %w", err)
	}
	if phone.Valid {
		tb.Phone = phone.String
	}
	return &tb, nil
}

// ListCustomerBookings returns paginated bookings for a customer.
func (r *repository) ListCustomerBookings(ctx context.Context, customerID uuid.UUID, f BookingFilter) ([]BookingInfo, int64, error) {
	where, args := buildListWhere("b.customer_id", customerID, f)
	return r.listBookings(ctx, where, args, f)
}

// ListShopBookings returns paginated bookings for a shop.
func (r *repository) ListShopBookings(ctx context.Context, shopID uuid.UUID, f BookingFilter) ([]BookingInfo, int64, error) {
	where, args := buildListWhere("b.shop_id", shopID, f)
	return r.listBookings(ctx, where, args, f)
}

func buildListWhere(field string, id uuid.UUID, f BookingFilter) (string, []any) {
	args := []any{id}
	conds := []string{fmt.Sprintf("%s = $1", field)}
	if f.Status != "" {
		args = append(args, f.Status)
		conds = append(conds, fmt.Sprintf("b.status::text = $%d", len(args)))
	}
	return "WHERE " + strings.Join(conds, " AND "), args
}

func (r *repository) listBookings(ctx context.Context, where string, args []any, f BookingFilter) ([]BookingInfo, int64, error) {
	countQuery := fmt.Sprintf("SELECT COUNT(*) FROM bookings b %s", where)
	var total int64
	if err := r.pool.QueryRow(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count bookings: %w", err)
	}

	pageSize := f.PageSize
	if pageSize < 1 || pageSize > 50 {
		pageSize = 20
	}
	page := f.Page
	if page < 1 {
		page = 1
	}
	offset := (page - 1) * pageSize

	offsetIdx := len(args) + 1
	limitIdx := offsetIdx + 1
	listArgs := append(args, offset, pageSize)

	query := fmt.Sprintf(`
		SELECT b.id, b.code, b.shop_id, s.name,
		       b.customer_id, u.full_name,
		       b.type::text, b.status::text,
		       b.scheduled_time, b.total_estimated_duration, b.created_at
		FROM bookings b
		JOIN shops s ON s.id = b.shop_id
		JOIN users u ON u.id = b.customer_id
		%s
		ORDER BY b.scheduled_time DESC
		OFFSET $%d LIMIT $%d
	`, where, offsetIdx, limitIdx)

	rows, err := r.pool.Query(ctx, query, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list bookings: %w", err)
	}
	defer rows.Close()

	items := []BookingInfo{}
	for rows.Next() {
		var bi BookingInfo
		var bType, bStatus string
		if err := rows.Scan(
			&bi.ID, &bi.Code, &bi.ShopID, &bi.ShopName,
			&bi.CustomerID, &bi.CustomerName,
			&bType, &bStatus,
			&bi.ScheduledTime, &bi.TotalEstimatedDuration, &bi.CreatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("scan booking: %w", err)
		}
		bi.Type = BookingType(bType)
		bi.Status = BookingStatus(bStatus)
		items = append(items, bi)
	}
	return items, total, rows.Err()
}

// getBookingParties fetches the customer, shop, and owner user IDs plus status
// for a booking. Used internally for permission checks and notifications.
func (r *repository) getBookingParties(ctx context.Context, bookingID uuid.UUID) (customerID, shopID, ownerUserID uuid.UUID, status, bookingType string, err error) {
	err = r.pool.QueryRow(ctx, `
		SELECT b.customer_id, b.shop_id, s.owner_id, b.status::text, b.type::text
		FROM bookings b
		JOIN shops s ON s.id = b.shop_id
		WHERE b.id = $1
	`, bookingID).Scan(&customerID, &shopID, &ownerUserID, &status, &bookingType)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrBookingNotFound
	}
	return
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
	if _, err := r.pool.Exec(ctx,
		"UPDATE bookings SET status = 'confirmed', updated_at = NOW() WHERE id = $1",
		bookingID,
	); err != nil {
		return uuid.Nil, fmt.Errorf("confirm booking: %w", err)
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
	if _, err := r.pool.Exec(ctx,
		"UPDATE bookings SET status = 'rejected', cancellation_reason = $2, updated_at = NOW() WHERE id = $1",
		bookingID, reason,
	); err != nil {
		return uuid.Nil, fmt.Errorf("reject booking: %w", err)
	}
	return customerID, nil
}

// CancelBookingAsCustomer cancels a booking by the customer.
// Allowed when status is pending, confirmed, or assigned (before checking begins).
func (r *repository) CancelBookingAsCustomer(ctx context.Context, bookingID, customerID uuid.UUID, reason string) (uuid.UUID, error) {
	_, _, ownerUserID, status, _, err := r.getBookingParties(ctx, bookingID)
	if err != nil {
		return uuid.Nil, err
	}
	// Verify the caller is actually the customer for this booking.
	var actualCustomer uuid.UUID
	if scanErr := r.pool.QueryRow(ctx,
		"SELECT customer_id FROM bookings WHERE id = $1", bookingID,
	).Scan(&actualCustomer); scanErr != nil {
		return uuid.Nil, ErrBookingNotFound
	}
	if actualCustomer != customerID {
		return uuid.Nil, ErrForbidden
	}

	cancellable := map[string]bool{
		string(StatusPending):   true,
		string(StatusConfirmed): true,
		string(StatusAssigned):  true,
	}
	if !cancellable[status] {
		return uuid.Nil, ErrInvalidBookingStatus
	}

	if _, err := r.pool.Exec(ctx, `
		UPDATE bookings
		SET status = 'cancelled', cancellation_reason = $2, updated_at = NOW()
		WHERE id = $1
	`, bookingID, reason); err != nil {
		return uuid.Nil, fmt.Errorf("cancel booking: %w", err)
	}
	return ownerUserID, nil
}

// CancelBookingAsOwner cancels a booking by the shop owner.
// Allowed when status is pending, confirmed, or assigned.
func (r *repository) CancelBookingAsOwner(ctx context.Context, bookingID, shopID uuid.UUID, reason string) (uuid.UUID, error) {
	customerID, bShopID, _, status, _, err := r.getBookingParties(ctx, bookingID)
	if err != nil {
		return uuid.Nil, err
	}
	if bShopID != shopID {
		return uuid.Nil, ErrBookingNotFound
	}
	cancellable := map[string]bool{
		string(StatusPending):   true,
		string(StatusConfirmed): true,
		string(StatusAssigned):  true,
	}
	if !cancellable[status] {
		return uuid.Nil, ErrInvalidBookingStatus
	}
	if _, err := r.pool.Exec(ctx, `
		UPDATE bookings
		SET status = 'cancelled', cancellation_reason = $2, updated_at = NOW()
		WHERE id = $1
	`, bookingID, reason); err != nil {
		return uuid.Nil, fmt.Errorf("cancel booking: %w", err)
	}
	return customerID, nil
}

// AssignTechnician assigns (or reassigns) a technician to a confirmed or assigned booking.
func (r *repository) AssignTechnician(ctx context.Context, bookingID, shopID, techID uuid.UUID) (*BookingDetail, error) {
	customerID, bShopID, _, status, _, err := r.getBookingParties(ctx, bookingID)
	if err != nil {
		return nil, err
	}
	if bShopID != shopID {
		return nil, ErrBookingNotFound
	}
	if status != string(StatusConfirmed) && status != string(StatusAssigned) {
		return nil, ErrInvalidBookingStatus
	}
	_ = customerID // used by caller for notification

	// Verify technician belongs to this shop and is active.
	var techExists bool
	if err := r.pool.QueryRow(ctx,
		"SELECT EXISTS(SELECT 1 FROM technicians WHERE id = $1 AND shop_id = $2 AND is_active = true)",
		techID, shopID,
	).Scan(&techExists); err != nil {
		return nil, fmt.Errorf("verify technician: %w", err)
	}
	if !techExists {
		return nil, ErrTechnicianNotFound
	}

	// Get booking duration and scheduled_time for availability check.
	var scheduledTime time.Time
	var totalDuration int
	if err := r.pool.QueryRow(ctx,
		"SELECT scheduled_time, total_estimated_duration FROM bookings WHERE id = $1",
		bookingID,
	).Scan(&scheduledTime, &totalDuration); err != nil {
		return nil, fmt.Errorf("get booking times: %w", err)
	}

	available, err := r.checkTechnicianAvailableQ(ctx, r.pool, techID, scheduledTime, totalDuration, bookingID)
	if err != nil {
		return nil, err
	}
	if !available {
		return nil, ErrSlotUnavailable
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	// Remove any existing assignment (delete + re-insert pattern — no is_current column).
	if _, err := tx.Exec(ctx,
		"DELETE FROM booking_assignments WHERE booking_id = $1", bookingID,
	); err != nil {
		return nil, fmt.Errorf("clear assignment: %w", err)
	}
	if _, err := tx.Exec(ctx,
		"INSERT INTO booking_assignments (booking_id, technician_id) VALUES ($1, $2)",
		bookingID, techID,
	); err != nil {
		return nil, fmt.Errorf("insert assignment: %w", err)
	}
	if _, err := tx.Exec(ctx,
		"UPDATE bookings SET status = 'assigned', updated_at = NOW() WHERE id = $1",
		bookingID,
	); err != nil {
		return nil, fmt.Errorf("set assigned status: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}
	return r.GetBookingAsOwner(ctx, bookingID, shopID)
}

// RescheduleDirectly updates scheduled_time for a pending booking (no approval needed).
func (r *repository) RescheduleDirectly(ctx context.Context, bookingID, customerID uuid.UUID, newTime time.Time) error {
	_, _, _, status, _, err := r.getBookingParties(ctx, bookingID)
	if err != nil {
		return err
	}
	var actualCustomer uuid.UUID
	if scanErr := r.pool.QueryRow(ctx,
		"SELECT customer_id FROM bookings WHERE id = $1", bookingID,
	).Scan(&actualCustomer); scanErr != nil {
		return ErrBookingNotFound
	}
	if actualCustomer != customerID {
		return ErrForbidden
	}
	if status != string(StatusPending) {
		return ErrRescheduleNotAllowed
	}

	// Re-verify availability at the new time.
	var shopID uuid.UUID
	var totalDuration int
	if err := r.pool.QueryRow(ctx,
		"SELECT shop_id, total_estimated_duration FROM bookings WHERE id = $1", bookingID,
	).Scan(&shopID, &totalDuration); err != nil {
		return fmt.Errorf("get booking data: %w", err)
	}
	available, err := r.checkSlotAvailable(ctx, shopID, newTime, totalDuration)
	if err != nil {
		return err
	}
	if !available {
		return ErrSlotUnavailable
	}

	if _, err := r.pool.Exec(ctx,
		"UPDATE bookings SET scheduled_time = $2, updated_at = NOW() WHERE id = $1",
		bookingID, newTime,
	); err != nil {
		return fmt.Errorf("reschedule booking: %w", err)
	}
	return nil
}

// CreateRescheduleRequest inserts a new reschedule_request record.
func (r *repository) CreateRescheduleRequest(ctx context.Context, bookingID, requesterID, responderID uuid.UUID, proposedTime time.Time, reason string) (*RescheduleInfo, error) {
	_, _, _, status, _, err := r.getBookingParties(ctx, bookingID)
	if err != nil {
		return nil, err
	}
	if status != string(StatusConfirmed) && status != string(StatusAssigned) {
		return nil, ErrRescheduleNotAllowed
	}

	// Enforce only one pending request per booking.
	var hasPending bool
	if err := r.pool.QueryRow(ctx,
		"SELECT EXISTS(SELECT 1 FROM reschedule_requests WHERE booking_id = $1 AND status = 'pending')",
		bookingID,
	).Scan(&hasPending); err != nil {
		return nil, fmt.Errorf("check pending reschedule: %w", err)
	}
	if hasPending {
		return nil, ErrPendingRescheduleExists
	}

	var info RescheduleInfo
	var reqName string
	err = r.pool.QueryRow(ctx, `
		INSERT INTO reschedule_requests (booking_id, requester_id, responder_id, proposed_time, reason)
		VALUES ($1, $2, $3, $4, NULLIF($5, ''))
		RETURNING id, booking_id, requester_id, responder_id, proposed_time,
		          COALESCE(reason, ''), status::text, requested_at
	`, bookingID, requesterID, responderID, proposedTime, reason).Scan(
		&info.ID, &info.BookingID, &info.RequesterID, &info.ResponderID,
		&info.ProposedTime, &info.Reason, &info.Status, &info.RequestedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("create reschedule request: %w", err)
	}

	// Populate requester name.
	_ = r.pool.QueryRow(ctx,
		"SELECT full_name FROM users WHERE id = $1", requesterID,
	).Scan(&reqName)
	info.RequesterName = reqName

	return &info, nil
}

// GetRescheduleRequestForRespond fetches a pending reschedule request and
// validates that the caller is the designated responder.
func (r *repository) GetRescheduleRequestForRespond(ctx context.Context, requestID, responderID uuid.UUID) (bookingID uuid.UUID, requesterID uuid.UUID, proposedTime time.Time, status string, err error) {
	err = r.pool.QueryRow(ctx, `
		SELECT booking_id, requester_id, proposed_time, status::text
		FROM reschedule_requests
		WHERE id = $1
	`, requestID).Scan(&bookingID, &requesterID, &proposedTime, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrRescheduleRequestNotFound
		return
	}
	if err != nil {
		err = fmt.Errorf("get reschedule request: %w", err)
		return
	}
	if status != "pending" {
		err = ErrRescheduleAlreadyResponded
		return
	}

	// Verify the caller is the designated responder.
	var dbResponderID pgtype.Text
	_ = r.pool.QueryRow(ctx,
		"SELECT responder_id::text FROM reschedule_requests WHERE id = $1", requestID,
	).Scan(&dbResponderID)
	if dbResponderID.Valid {
		rID, _ := uuid.Parse(dbResponderID.String)
		if rID != responderID {
			err = ErrNotRescheduleResponder
		}
	} else {
		err = ErrNotRescheduleResponder
	}
	return
}

// ApproveRescheduleRequest approves the request, updates booking time, and
// unassigns the technician if they are no longer available at the new time.
func (r *repository) ApproveRescheduleRequest(ctx context.Context, requestID, responderID, bookingID uuid.UUID, proposedTime time.Time) (uuid.UUID, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	var bookingStatus string
	var totalDuration int
	if err := tx.QueryRow(ctx,
		"SELECT status::text, total_estimated_duration FROM bookings WHERE id = $1",
		bookingID,
	).Scan(&bookingStatus, &totalDuration); err != nil {
		return uuid.Nil, fmt.Errorf("get booking: %w", err)
	}

	// Update booking scheduled_time.
	if _, err := tx.Exec(ctx,
		"UPDATE bookings SET scheduled_time = $2, updated_at = NOW() WHERE id = $1",
		bookingID, proposedTime,
	); err != nil {
		return uuid.Nil, fmt.Errorf("update scheduled_time: %w", err)
	}

	// If assigned, check if the technician is still free at the new time.
	if bookingStatus == string(StatusAssigned) {
		var techID pgtype.Text
		_ = tx.QueryRow(ctx, `
			SELECT technician_id::text FROM booking_assignments
			WHERE booking_id = $1 ORDER BY assigned_at DESC LIMIT 1
		`, bookingID).Scan(&techID)

		if techID.Valid {
			tID, _ := uuid.Parse(techID.String)
			ok, err := r.checkTechnicianAvailableQ(ctx, tx, tID, proposedTime, totalDuration, bookingID)
			if err != nil {
				return uuid.Nil, err
			}
			if !ok {
				if _, err := tx.Exec(ctx,
					"DELETE FROM booking_assignments WHERE booking_id = $1", bookingID,
				); err != nil {
					return uuid.Nil, fmt.Errorf("remove assignment: %w", err)
				}
				if _, err := tx.Exec(ctx,
					"UPDATE bookings SET status = 'confirmed', updated_at = NOW() WHERE id = $1",
					bookingID,
				); err != nil {
					return uuid.Nil, fmt.Errorf("reset to confirmed: %w", err)
				}
			}
		}
	}

	// Mark the request approved.
	var requesterID uuid.UUID
	if err := tx.QueryRow(ctx, `
		UPDATE reschedule_requests
		SET status = 'approved', responder_id = $2, responded_at = NOW()
		WHERE id = $1
		RETURNING requester_id
	`, requestID, responderID).Scan(&requesterID); err != nil {
		return uuid.Nil, fmt.Errorf("approve request: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, fmt.Errorf("commit tx: %w", err)
	}
	return requesterID, nil
}

// RejectRescheduleRequest rejects the request.
func (r *repository) RejectRescheduleRequest(ctx context.Context, requestID, responderID uuid.UUID, reason string) (uuid.UUID, error) {
	var requesterID uuid.UUID
	err := r.pool.QueryRow(ctx, `
		UPDATE reschedule_requests
		SET status = 'rejected', rejection_reason = NULLIF($3, ''),
		    responder_id = $2, responded_at = NOW()
		WHERE id = $1
		RETURNING requester_id
	`, requestID, responderID, reason).Scan(&requesterID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrRescheduleRequestNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("reject request: %w", err)
	}
	return requesterID, nil
}
