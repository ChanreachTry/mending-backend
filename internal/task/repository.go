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
)

type Repository interface {
	GetTechnicianID(ctx context.Context, userID uuid.UUID) (technicianID uuid.UUID, err error)
	ListTasks(ctx context.Context, technicianID uuid.UUID, f TaskFilter) ([]TaskSummary, int64, error)
	GetTaskDetail(ctx context.Context, bookingID, technicianID uuid.UUID) (*TaskDetail, error)
	UpdateTaskStatus(ctx context.Context, bookingID, technicianID uuid.UUID, newStatus, note string) error
	GetRepairReport(ctx context.Context, bookingID, technicianID uuid.UUID) (*RepairReport, error)
	AddReportImage(ctx context.Context, bookingID, bookingServiceID uuid.UUID, technicianID uuid.UUID, imageURL string) (*ReportImage, error)
	UpdateRepairSummary(ctx context.Context, bookingID, technicianID uuid.UUID, summary string) (*RepairReport, error)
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
		ORDER BY rri.uploaded_at ASC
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
	var repairSummary pgtype.Text
	err := r.pool.QueryRow(ctx, `
		SELECT b.status::text, b.type::text, rr.summary
		FROM bookings b
		JOIN booking_assignments ba ON ba.booking_id = b.id
		LEFT JOIN repair_reports rr ON rr.booking_id = b.id
		WHERE b.id = $1 AND ba.technician_id = $2
	`, bookingID, technicianID).Scan(&currentStatus, &bookingType, &repairSummary)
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

	// Completing requires a non-empty repair report summary.
	if newStatus == "completed" && (!repairSummary.Valid || strings.TrimSpace(repairSummary.String) == "") {
		return ErrReportSummaryRequired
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
			WHERE  invoice_id = $1 AND NOT is_cancelled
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

// AddReportImage adds a completion image for a booking_service (max 2 per service).
func (r *repository) AddReportImage(ctx context.Context, bookingID, bookingServiceID uuid.UUID, technicianID uuid.UUID, imageURL string) (*ReportImage, error) {
	// Verify assignment.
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

	// Verify the service belongs to this booking.
	var svcExists bool
	if err := r.pool.QueryRow(ctx,
		"SELECT EXISTS(SELECT 1 FROM booking_services WHERE id = $1 AND booking_id = $2)",
		bookingServiceID, bookingID,
	).Scan(&svcExists); err != nil {
		return nil, fmt.Errorf("verify service: %w", err)
	}
	if !svcExists {
		return nil, ErrServiceNotInBooking
	}

	// Get repair_report_id.
	var reportID uuid.UUID
	if err := r.pool.QueryRow(ctx,
		"SELECT id FROM repair_reports WHERE booking_id = $1",
		bookingID,
	).Scan(&reportID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrReportNotFound
		}
		return nil, fmt.Errorf("get repair report: %w", err)
	}

	// Enforce max 2 images per (repair_report_id, booking_service_id).
	var count int
	if err := r.pool.QueryRow(ctx,
		"SELECT COUNT(*) FROM repair_report_images WHERE repair_report_id = $1 AND booking_service_id = $2",
		reportID, bookingServiceID,
	).Scan(&count); err != nil {
		return nil, fmt.Errorf("count images: %w", err)
	}
	if count >= 2 {
		return nil, ErrImageLimitReached
	}

	var img ReportImage
	var svcName string
	if err := r.pool.QueryRow(ctx, `
		INSERT INTO repair_report_images (repair_report_id, booking_service_id, image_url)
		VALUES ($1, $2, $3)
		RETURNING id, booking_service_id, uploaded_at
	`, reportID, bookingServiceID, imageURL).Scan(&img.ID, &img.BookingServiceID, &img.UploadedAt); err != nil {
		return nil, fmt.Errorf("insert report image: %w", err)
	}
	img.ImageURL = imageURL
	_ = r.pool.QueryRow(ctx,
		"SELECT service_name FROM booking_services WHERE id = $1", bookingServiceID,
	).Scan(&svcName)
	img.ServiceName = svcName
	return &img, nil
}

// UpdateRepairSummary sets the summary on the repair report.
func (r *repository) UpdateRepairSummary(ctx context.Context, bookingID, technicianID uuid.UUID, summary string) (*RepairReport, error) {
	// Verify assignment.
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

	var rr RepairReport
	var scannedSummary pgtype.Text
	if err := r.pool.QueryRow(ctx, `
		UPDATE repair_reports
		SET summary = $2, updated_at = NOW()
		WHERE booking_id = $1
		RETURNING id, booking_id, summary, created_at, updated_at
	`, bookingID, summary).Scan(
		&rr.ID, &rr.BookingID, &scannedSummary, &rr.CreatedAt, &rr.UpdatedAt,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrReportNotFound
		}
		return nil, fmt.Errorf("update summary: %w", err)
	}
	if scannedSummary.Valid {
		rr.Summary = &scannedSummary.String
	}

	images, err := r.pool.Query(ctx, `
		SELECT rri.id, rri.booking_service_id, bs.service_name, rri.image_url, rri.uploaded_at
		FROM repair_report_images rri
		JOIN booking_services bs ON bs.id = rri.booking_service_id
		WHERE rri.repair_report_id = $1
		ORDER BY rri.uploaded_at ASC
	`, rr.ID)
	if err != nil {
		return nil, fmt.Errorf("query images: %w", err)
	}
	defer images.Close()

	rr.Images = []ReportImage{}
	for images.Next() {
		var img ReportImage
		if err := images.Scan(&img.ID, &img.BookingServiceID, &img.ServiceName, &img.ImageURL, &img.UploadedAt); err != nil {
			return nil, fmt.Errorf("scan image: %w", err)
		}
		rr.Images = append(rr.Images, img)
	}
	return &rr, images.Err()
}
