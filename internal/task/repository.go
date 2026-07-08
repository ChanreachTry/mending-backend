package task

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ChanreachTry/mending-backend/internal/db/sqlc"
)

type Repository interface {
	GetTechnicianID(ctx context.Context, userID uuid.UUID) (technicianID uuid.UUID, err error)
	ListTasks(ctx context.Context, technicianID uuid.UUID, f TaskFilter) ([]TaskSummary, int64, error)
	GetTaskDetail(ctx context.Context, bookingID, technicianID uuid.UUID) (*TaskDetail, error)
	UpdateTaskStatus(ctx context.Context, bookingID, technicianID uuid.UUID, newStatus, note string) error
	GetRepairReport(ctx context.Context, bookingID, technicianID uuid.UUID) (*RepairReport, error)
	SubmitRepairReport(ctx context.Context, bookingID, technicianID uuid.UUID, summary string, imageURLsByService map[uuid.UUID][]string) error
	AddNote(ctx context.Context, bookingID, technicianID uuid.UUID, note string) (*StatusLog, error)
	GetCustomerIDAndCode(ctx context.Context, bookingID uuid.UUID) (customerID uuid.UUID, code string, err error)
	GetShopOwnerUserIDForBooking(ctx context.Context, bookingID uuid.UUID) (uuid.UUID, error)
	GetTechnicianName(ctx context.Context, technicianID uuid.UUID) (string, error)
	GetAssignedTechnicianUserIDs(ctx context.Context, bookingID uuid.UUID) ([]uuid.UUID, error)
	CreateNotification(ctx context.Context, userID uuid.UUID, role, notifType, title, body string, metadata []byte) error
}

type repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return &repository{pool: pool}
}

// GetTechnicianID resolves the technician record for a user, confirming they are active.
func (r *repository) GetTechnicianID(ctx context.Context, userID uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	var isActive bool
	err := r.pool.QueryRow(ctx,
		"SELECT id, is_active FROM technicians WHERE user_id = $1 LIMIT 1",
		userID,
	).Scan(&id, &isActive)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrTaskNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("get technician: %w", err)
	}
	if !isActive {
		return uuid.Nil, ErrTechnicianNotActive
	}
	return id, nil
}

// ListTasks returns paginated bookings assigned to the given technician.
func (r *repository) ListTasks(ctx context.Context, technicianID uuid.UUID, f TaskFilter) ([]TaskSummary, int64, error) {
	args := []any{technicianID}
	conds := []string{"ba.technician_id = $1"}
	if f.Status != "" {
		args = append(args, f.Status)
		conds = append(conds, fmt.Sprintf("b.status::text = $%d", len(args)))
	}
	where := "WHERE " + strings.Join(conds, " AND ")

	var total int64
	if err := r.pool.QueryRow(ctx,
		fmt.Sprintf(`SELECT COUNT(*) FROM bookings b
		             JOIN booking_assignments ba ON ba.booking_id = b.id
		             %s`, where), args...,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count tasks: %w", err)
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
		SELECT b.id, b.code, s.name, b.type::text, b.status::text,
		       b.scheduled_time, b.total_estimated_duration,
		       COALESCE(b.address_line, ''),
		       u.full_name, ba.assigned_at, b.created_at
		FROM bookings b
		JOIN booking_assignments ba ON ba.booking_id = b.id
		JOIN shops s ON s.id = b.shop_id
		JOIN users u ON u.id = b.customer_id
		%s
		ORDER BY b.scheduled_time DESC
		OFFSET $%d LIMIT $%d
	`, where, offsetIdx, limitIdx)

	rows, err := r.pool.Query(ctx, query, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list tasks: %w", err)
	}
	defer rows.Close()

	items := []TaskSummary{}
	for rows.Next() {
		var t TaskSummary
		if err := rows.Scan(
			&t.ID, &t.Code, &t.ShopName, &t.Type, &t.Status,
			&t.ScheduledTime, &t.TotalEstimatedDuration,
			&t.AddressLine, &t.CustomerName, &t.AssignedAt, &t.CreatedAt,
		); err != nil {
			return nil, 0, fmt.Errorf("scan task: %w", err)
		}
		items = append(items, t)
	}
	return items, total, rows.Err()
}

// GetTaskDetail fetches full booking detail, verifying technician assignment.
func (r *repository) GetTaskDetail(ctx context.Context, bookingID, technicianID uuid.UUID) (*TaskDetail, error) {
	var d TaskDetail
	err := r.pool.QueryRow(ctx, `
		SELECT b.id, b.code, s.name, b.type::text, b.status::text,
		       b.scheduled_time, b.total_estimated_duration,
		       COALESCE(b.address_line, ''),
		       u.full_name, ba.assigned_at, b.created_at
		FROM bookings b
		JOIN booking_assignments ba ON ba.booking_id = b.id
		JOIN shops s ON s.id = b.shop_id
		JOIN users u ON u.id = b.customer_id
		WHERE b.id = $1 AND ba.technician_id = $2
	`, bookingID, technicianID).Scan(
		&d.ID, &d.Code, &d.ShopName, &d.Type, &d.Status,
		&d.ScheduledTime, &d.TotalEstimatedDuration,
		&d.AddressLine, &d.CustomerName, &d.AssignedAt, &d.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrTaskNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get task: %w", err)
	}

	var fetchErr error
	d.Services, fetchErr = r.fetchServices(ctx, bookingID)
	if fetchErr != nil {
		return nil, fetchErr
	}
	d.StatusLogs, fetchErr = r.fetchStatusLogs(ctx, bookingID)
	if fetchErr != nil {
		return nil, fetchErr
	}
	d.RepairReport, fetchErr = r.fetchRepairReport(ctx, bookingID)
	if fetchErr != nil {
		return nil, fetchErr
	}
	return &d, nil
}

func (r *repository) fetchServices(ctx context.Context, bookingID uuid.UUID) ([]ServiceItem, error) {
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
		return nil, fmt.Errorf("query services: %w", err)
	}
	defer rows.Close()

	svcs := []ServiceItem{}
	for rows.Next() {
		var si ServiceItem
		var svcID pgtype.Text
		var maxPrice pgtype.Text
		if err := rows.Scan(
			&si.ID, &svcID, &si.ServiceName,
			&si.PricingMode, &si.MinPrice, &maxPrice,
			&si.ServiceType, &si.Quantity, &si.EstimatedDuration,
			&si.CustomerNote, &si.Status,
		); err != nil {
			return nil, fmt.Errorf("scan service: %w", err)
		}
		if svcID.Valid {
			id, _ := uuid.Parse(svcID.String)
			si.ServiceID = &id
		}
		if maxPrice.Valid {
			s := maxPrice.String
			si.MaxPrice = &s
		}
		svcs = append(svcs, si)
	}
	return svcs, rows.Err()
}

func (r *repository) fetchStatusLogs(ctx context.Context, bookingID uuid.UUID) ([]StatusLog, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, status::text, note, created_at
		FROM booking_status_logs
		WHERE booking_id = $1
		ORDER BY created_at ASC
	`, bookingID)
	if err != nil {
		return nil, fmt.Errorf("query status logs: %w", err)
	}
	defer rows.Close()

	logs := []StatusLog{}
	for rows.Next() {
		var sl StatusLog
		var note pgtype.Text
		if err := rows.Scan(&sl.ID, &sl.Status, &note, &sl.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan status log: %w", err)
		}
		if note.Valid {
			sl.Note = &note.String
		}
		logs = append(logs, sl)
	}
	return logs, rows.Err()
}

func (r *repository) fetchRepairReport(ctx context.Context, bookingID uuid.UUID) (*RepairReport, error) {
	var rr RepairReport
	var summary pgtype.Text
	err := r.pool.QueryRow(ctx, `
		SELECT id, booking_id, summary, created_at, updated_at
		FROM repair_reports
		WHERE booking_id = $1
	`, bookingID).Scan(&rr.ID, &rr.BookingID, &summary, &rr.CreatedAt, &rr.UpdatedAt)
	if summary.Valid {
		rr.Summary = &summary.String
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get repair report: %w", err)
	}

	rows, err := r.pool.Query(ctx, `
		SELECT rri.id, rri.booking_service_id, bs.service_name, rri.image_url, rri.uploaded_at
		FROM repair_report_images rri
		JOIN booking_services bs ON bs.id = rri.booking_service_id
		WHERE rri.repair_report_id = $1
		ORDER BY rri.uploaded_at ASC, rri.id ASC
	`, rr.ID)
	if err != nil {
		return nil, fmt.Errorf("query report images: %w", err)
	}
	defer rows.Close()

	rr.Images = []ReportImage{}
	for rows.Next() {
		var img ReportImage
		if err := rows.Scan(&img.ID, &img.BookingServiceID, &img.ServiceName, &img.ImageURL, &img.UploadedAt); err != nil {
			return nil, fmt.Errorf("scan report image: %w", err)
		}
		rr.Images = append(rr.Images, img)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return &rr, nil
}

// UpdateTaskStatus transitions booking status, writes a status log entry,
// and auto-creates the repair_report when transitioning to 'checking'.
func (r *repository) UpdateTaskStatus(ctx context.Context, bookingID, technicianID uuid.UUID, newStatus, note string) error {
	// Fetch current booking status, type, and repair summary in one query.
	var currentStatus, bookingType string
	err := r.pool.QueryRow(ctx, `
		SELECT b.status::text, b.type::text
		FROM bookings b
		JOIN booking_assignments ba ON ba.booking_id = b.id
		WHERE b.id = $1 AND ba.technician_id = $2
	`, bookingID, technicianID).Scan(&currentStatus, &bookingType)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrTaskNotFound
	}
	if err != nil {
		return fmt.Errorf("get booking status: %w", err)
	}

	transitions := inStoreTransitions
	if bookingType == "on_site" {
		transitions = onSiteTransitions
	}
	expected, ok := transitions[currentStatus]
	if !ok || expected != newStatus {
		return ErrInvalidTransition
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	if _, err := tx.Exec(ctx,
		"UPDATE bookings SET status = $2::booking_status, updated_at = NOW() WHERE id = $1",
		bookingID, newStatus,
	); err != nil {
		return fmt.Errorf("update booking status: %w", err)
	}

	noteParam := pgtype.Text{}
	if note != "" {
		noteParam = pgtype.Text{String: note, Valid: true}
	}
	if _, err := tx.Exec(ctx,
		"INSERT INTO booking_status_logs (booking_id, status, note) VALUES ($1, $2::booking_status, $3)",
		bookingID, newStatus, noteParam,
	); err != nil {
		return fmt.Errorf("insert status log: %w", err)
	}

	// Auto-create repair_report and invoice when work begins (checking phase).
	if newStatus == "checking" {
		if _, err := tx.Exec(ctx,
			"INSERT INTO repair_reports (booking_id) VALUES ($1) ON CONFLICT (booking_id) DO NOTHING",
			bookingID,
		); err != nil {
			return fmt.Errorf("create repair report: %w", err)
		}
		if err := r.autoCreateInvoice(ctx, tx, bookingID); err != nil {
			return fmt.Errorf("create invoice: %w", err)
		}
	}

	return tx.Commit(ctx)
}

// autoCreateInvoice inserts an invoice for the booking (if not already present) and
// pre-populates items from booking_services using min_price as the starting unit_price.
func (r *repository) autoCreateInvoice(ctx context.Context, tx pgx.Tx, bookingID uuid.UUID) error {
	var invoiceID uuid.UUID
	err := tx.QueryRow(ctx,
		"INSERT INTO invoices (booking_id) VALUES ($1) ON CONFLICT (booking_id) DO NOTHING RETURNING id",
		bookingID,
	).Scan(&invoiceID)
	if errors.Is(err, pgx.ErrNoRows) {
		// Invoice already existed — leave it untouched.
		return nil
	}
	if err != nil {
		return err
	}

	// Pre-populate items from booking_services (non-cancelled).
	if _, err := tx.Exec(ctx, `
		INSERT INTO invoice_items
		       (invoice_id, name, quantity, unit_price, sort_order)
		SELECT $1, bs.service_name, bs.quantity, bs.min_price,
		       ROW_NUMBER() OVER (ORDER BY bs.added_at)
		FROM   booking_services bs
		WHERE  bs.booking_id = $2 AND bs.status != 'cancelled'
	`, invoiceID, bookingID); err != nil {
		return err
	}

	// Calculate initial subtotal / total.
	_, err = tx.Exec(ctx, `
		WITH new_sub AS (
			SELECT COALESCE(SUM(unit_price * quantity), 0) AS sub
			FROM   invoice_items
			WHERE  invoice_id = $1
		)
		UPDATE invoices SET
			subtotal   = new_sub.sub,
			total      = GREATEST(0, new_sub.sub - invoices.discount),
			updated_at = NOW()
		FROM new_sub
		WHERE invoices.id = $1
	`, invoiceID)
	return err
}

// GetRepairReport returns the repair report for a booking (technician must be assigned).
func (r *repository) GetRepairReport(ctx context.Context, bookingID, technicianID uuid.UUID) (*RepairReport, error) {
	var exists bool
	if err := r.pool.QueryRow(ctx,
		"SELECT EXISTS(SELECT 1 FROM booking_assignments WHERE booking_id = $1 AND technician_id = $2)",
		bookingID, technicianID,
	).Scan(&exists); err != nil {
		return nil, fmt.Errorf("verify assignment: %w", err)
	}
	if !exists {
		return nil, ErrTaskNotFound
	}

	rr, err := r.fetchRepairReport(ctx, bookingID)
	if err != nil {
		return nil, err
	}
	if rr == nil {
		return nil, ErrReportNotFound
	}
	return rr, nil
}

// SubmitRepairReport sets the summary (if non-empty) and adds completion
// images grouped by booking_service (max maxCompletionImagesPerServiceUnit
// per quantity unit, not per service row), all in one transaction — the
// technician submits the whole report atomically rather than uploading each
// image as a separate request.
func (r *repository) SubmitRepairReport(ctx context.Context, bookingID, technicianID uuid.UUID, summary string, imageURLsByService map[uuid.UUID][]string) error {
	// Verify assignment.
	var exists bool
	if err := r.pool.QueryRow(ctx,
		"SELECT EXISTS(SELECT 1 FROM booking_assignments WHERE booking_id = $1 AND technician_id = $2)",
		bookingID, technicianID,
	).Scan(&exists); err != nil {
		return fmt.Errorf("verify assignment: %w", err)
	}
	if !exists {
		return ErrTaskNotFound
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	var reportID uuid.UUID
	if err := tx.QueryRow(ctx, "SELECT id FROM repair_reports WHERE booking_id = $1", bookingID).Scan(&reportID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrReportNotFound
		}
		return fmt.Errorf("get repair report: %w", err)
	}

	if summary != "" {
		if _, err := tx.Exec(ctx,
			"UPDATE repair_reports SET summary = $2, updated_at = NOW() WHERE id = $1",
			reportID, summary,
		); err != nil {
			return fmt.Errorf("update summary: %w", err)
		}
	}

	for serviceID, urls := range imageURLsByService {
		if len(urls) == 0 {
			continue
		}

		var quantity int
		if err := tx.QueryRow(ctx, `
			SELECT COALESCE(
				(SELECT ii.quantity
				 FROM invoices inv
				 JOIN invoice_items ii ON ii.invoice_id = inv.id AND ii.name = bs.service_name
				 WHERE inv.booking_id = bs.booking_id
				 ORDER BY ii.quantity DESC
				 LIMIT 1),
				bs.quantity
			)
			FROM booking_services bs
			WHERE bs.id = $1 AND bs.booking_id = $2
		`, serviceID, bookingID).Scan(&quantity); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrServiceNotInBooking
			}
			return fmt.Errorf("verify service: %w", err)
		}

		var count int
		if err := tx.QueryRow(ctx,
			"SELECT COUNT(*) FROM repair_report_images WHERE repair_report_id = $1 AND booking_service_id = $2",
			reportID, serviceID,
		).Scan(&count); err != nil {
			return fmt.Errorf("count images: %w", err)
		}
		maxImages := quantity * maxCompletionImagesPerServiceUnit
		if count+len(urls) > maxImages {
			return fmt.Errorf("maximum %d completion images already uploaded for this service (%d per quantity unit): %w",
				maxImages, maxCompletionImagesPerServiceUnit, ErrImageLimitReached)
		}

		for _, url := range urls {
			if _, err := tx.Exec(ctx, `
				INSERT INTO repair_report_images (repair_report_id, booking_service_id, image_url)
				VALUES ($1, $2, $3)
			`, reportID, serviceID, url); err != nil {
				return fmt.Errorf("insert report image: %w", err)
			}
		}
	}

	return tx.Commit(ctx)
}

// AddNote inserts a note into booking_status_logs under the current booking status
// without changing the status itself.
func (r *repository) AddNote(ctx context.Context, bookingID, technicianID uuid.UUID, note string) (*StatusLog, error) {
	var currentStatus string
	err := r.pool.QueryRow(ctx, `
		SELECT b.status::text
		FROM bookings b
		JOIN booking_assignments ba ON ba.booking_id = b.id
		WHERE b.id = $1 AND ba.technician_id = $2
	`, bookingID, technicianID).Scan(&currentStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrTaskNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("verify assignment: %w", err)
	}

	var sl StatusLog
	var scannedNote pgtype.Text
	if err := r.pool.QueryRow(ctx,
		`INSERT INTO booking_status_logs (booking_id, status, note, technician_id)
		 VALUES ($1, $2::booking_status, $3, $4)
		 RETURNING id, status::text, note, created_at`,
		bookingID, currentStatus, note, technicianID,
	).Scan(&sl.ID, &sl.Status, &scannedNote, &sl.CreatedAt); err != nil {
		return nil, fmt.Errorf("insert note: %w", err)
	}
	if scannedNote.Valid {
		sl.Note = &scannedNote.String
	}
	return &sl, nil
}

// GetTechnicianName returns the full name of the user linked to a technician record.
func (r *repository) GetTechnicianName(ctx context.Context, technicianID uuid.UUID) (string, error) {
	var name string
	err := r.pool.QueryRow(ctx,
		`SELECT u.full_name FROM users u JOIN technicians t ON t.user_id = u.id WHERE t.id = $1`,
		technicianID,
	).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrTaskNotFound
	}
	if err != nil {
		return "", fmt.Errorf("get technician name: %w", err)
	}
	return name, nil
}

// GetCustomerIDAndCode fetches the customer and code for a booking, used to
// notify the customer when a technician adds a note.
func (r *repository) GetCustomerIDAndCode(ctx context.Context, bookingID uuid.UUID) (uuid.UUID, string, error) {
	var customerID uuid.UUID
	var code string
	err := r.pool.QueryRow(ctx,
		`SELECT customer_id, code FROM bookings WHERE id = $1`,
		bookingID,
	).Scan(&customerID, &code)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, "", ErrTaskNotFound
	}
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("get booking customer: %w", err)
	}
	return customerID, code, nil
}

// GetShopOwnerUserIDForBooking fetches the shop owner's user ID for a
// booking, used to notify them when a technician adds a note.
func (r *repository) GetShopOwnerUserIDForBooking(ctx context.Context, bookingID uuid.UUID) (uuid.UUID, error) {
	var ownerUserID uuid.UUID
	err := r.pool.QueryRow(ctx,
		`SELECT s.owner_id FROM shops s
		 JOIN bookings b ON b.shop_id = s.id
		 WHERE b.id = $1`,
		bookingID,
	).Scan(&ownerUserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrTaskNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("get shop owner for booking: %w", err)
	}
	return ownerUserID, nil
}

// GetAssignedTechnicianUserIDs returns the user IDs of every technician
// assigned to the booking, used to fan a status/note update out to
// co-assigned technicians other than whoever made the change.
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

// CreateNotification persists a notification row for the notifications page
// / unread count. Paired with notification.Hub.Publish for the live SSE push.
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
