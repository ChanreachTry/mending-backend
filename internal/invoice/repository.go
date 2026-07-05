package invoice

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ChanreachTry/mending-backend/internal/db/sqlc"
)

type Repository interface {
	GetByBookingID(ctx context.Context, bookingID uuid.UUID) (*Invoice, error)
	VerifyOwner(ctx context.Context, userID, bookingID uuid.UUID) error
	VerifyTechnician(ctx context.Context, userID, bookingID uuid.UUID) error
	ReplaceItems(ctx context.Context, bookingID uuid.UUID, items []ReplaceItemInput, discount float64) (*Invoice, error)
	ReplaceItemsAsTechnician(ctx context.Context, bookingID uuid.UUID, items []TechnicianReplaceItemInput) (*Invoice, error)
	FinalizeInvoice(ctx context.Context, bookingID uuid.UUID) (*Invoice, error)
	GetNotifyParties(ctx context.Context, bookingID uuid.UUID) (NotifyParties, error)
	GetUserNameAndEmail(ctx context.Context, userID uuid.UUID) (email, fullName string, err error)
	CreateNotification(ctx context.Context, userID uuid.UUID, role, notifType, title, body string, metadata []byte) error
}

type repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return &repository{pool: pool}
}

// GetByBookingID returns the invoice with all active (non-cancelled) items.
func (r *repository) GetByBookingID(ctx context.Context, bookingID uuid.UUID) (*Invoice, error) {
	var inv Invoice
	err := r.pool.QueryRow(ctx, `
		SELECT id, code, booking_id,
		       subtotal::text, discount::text, total::text,
		       status::text, created_at, updated_at
		FROM invoices
		WHERE booking_id = $1
	`, bookingID).Scan(
		&inv.ID, &inv.Code, &inv.BookingID,
		&inv.Subtotal, &inv.Discount, &inv.Total,
		&inv.Status, &inv.CreatedAt, &inv.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvoiceNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get invoice: %w", err)
	}

	items, err := r.fetchItems(ctx, inv.ID)
	if err != nil {
		return nil, err
	}
	inv.Items = items
	return &inv, nil
}

func (r *repository) fetchItems(ctx context.Context, invoiceID uuid.UUID) ([]InvoiceItem, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, invoice_id, name, quantity, unit_price::text, sort_order, created_at, updated_at
		FROM invoice_items
		WHERE invoice_id = $1
		ORDER BY sort_order, created_at
	`, invoiceID)
	if err != nil {
		return nil, fmt.Errorf("fetch items: %w", err)
	}
	defer rows.Close()

	items := []InvoiceItem{}
	for rows.Next() {
		var it InvoiceItem
		if err := rows.Scan(
			&it.ID, &it.InvoiceID, &it.Name,
			&it.Quantity, &it.UnitPrice, &it.SortOrder, &it.CreatedAt, &it.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan item: %w", err)
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

// VerifyOwner checks that userID is the shop owner for this booking.
func (r *repository) VerifyOwner(ctx context.Context, userID, bookingID uuid.UUID) error {
	var ok bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM bookings b
			JOIN shops s ON s.id = b.shop_id
			WHERE b.id = $1 AND s.owner_id = $2
		)
	`, bookingID, userID).Scan(&ok)
	if err != nil {
		return fmt.Errorf("verify owner: %w", err)
	}
	if !ok {
		return ErrForbidden
	}
	return nil
}

// VerifyTechnician checks that userID is a technician assigned to this booking.
func (r *repository) VerifyTechnician(ctx context.Context, userID, bookingID uuid.UUID) error {
	var ok bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM booking_assignments ba
			JOIN technicians t ON t.id = ba.technician_id
			WHERE ba.booking_id = $1 AND t.user_id = $2
		)
	`, bookingID, userID).Scan(&ok)
	if err != nil {
		return fmt.Errorf("verify technician: %w", err)
	}
	if !ok {
		return ErrForbidden
	}
	return nil
}

// getInvoiceForMutate fetches invoiceID + status, returning ErrInvoiceNotFound or ErrFinalized.
func (r *repository) getInvoiceForMutate(ctx context.Context, tx pgx.Tx, bookingID uuid.UUID) (uuid.UUID, error) {
	var invoiceID uuid.UUID
	var status string
	var querier interface {
		QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	}
	if tx != nil {
		querier = tx
	} else {
		querier = r.pool
	}
	err := querier.QueryRow(ctx, `
		SELECT id, status::text FROM invoices WHERE booking_id = $1
	`, bookingID).Scan(&invoiceID, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrInvoiceNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("get invoice for mutate: %w", err)
	}
	if status == "finalized" {
		return uuid.Nil, ErrFinalized
	}
	return invoiceID, nil
}

// recalcTotals recomputes subtotal and total from all remaining items within a transaction.
func (r *repository) recalcTotals(ctx context.Context, tx pgx.Tx, invoiceID uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		WITH new_sub AS (
			SELECT COALESCE(SUM(GREATEST(unit_price, 0) * quantity), 0) AS sub
			FROM invoice_items
			WHERE invoice_id = $1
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

// syncAddonBookingServices replaces the is_addon=true booking_services rows
// with one row per invoice item that has no matching original (is_addon=false)
// service by name. Must be called inside an open transaction, after invoice
// items have been written.
func (r *repository) syncAddonBookingServices(ctx context.Context, tx pgx.Tx, bookingID, invoiceID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `
		DELETE FROM booking_services WHERE booking_id = $1 AND is_addon = true
	`, bookingID); err != nil {
		return fmt.Errorf("clear addon booking services: %w", err)
	}

	_, err := tx.Exec(ctx, `
		INSERT INTO booking_services
		    (booking_id, service_name, pricing_mode, min_price, service_type, quantity, estimated_duration, is_addon)
		SELECT $1, ii.name, 'fixed'::pricing_mode, GREATEST(ii.unit_price, 0), 'repair'::service_type, ii.quantity, 1, true
		FROM invoice_items ii
		WHERE ii.invoice_id = $2
		  AND NOT EXISTS (
		      SELECT 1 FROM booking_services bs
		      WHERE bs.booking_id = $1
		        AND bs.is_addon = false
		        AND LOWER(bs.service_name) = LOWER(ii.name)
		  )
	`, bookingID, invoiceID)
	if err != nil {
		return fmt.Errorf("sync addon booking services: %w", err)
	}
	return nil
}

// ReplaceItems atomically clears all existing line items and re-inserts the
// given list, sets the discount, and recalculates totals — used by the
// shop-owner invoice editor, which always submits its full draft rather than
// diffing individual line changes against the backend.
func (r *repository) ReplaceItems(ctx context.Context, bookingID uuid.UUID, items []ReplaceItemInput, discount float64) (*Invoice, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	invoiceID, err := r.getInvoiceForMutate(ctx, tx, bookingID)
	if err != nil {
		return nil, err
	}

	if _, err := tx.Exec(ctx, "DELETE FROM invoice_items WHERE invoice_id = $1", invoiceID); err != nil {
		return nil, fmt.Errorf("clear items: %w", err)
	}

	for sortOrder, item := range items {
		if _, err := tx.Exec(ctx, `
			INSERT INTO invoice_items (invoice_id, name, quantity, unit_price, sort_order)
			VALUES ($1, $2, $3, $4, $5)
		`, invoiceID, item.Name, item.Quantity, item.UnitPrice, sortOrder+1); err != nil {
			return nil, fmt.Errorf("insert item: %w", err)
		}
	}

	if _, err := tx.Exec(ctx, `
		UPDATE invoices SET discount = $2, updated_at = NOW() WHERE id = $1
	`, invoiceID, discount); err != nil {
		return nil, fmt.Errorf("update discount: %w", err)
	}

	if err := r.recalcTotals(ctx, tx, invoiceID); err != nil {
		return nil, fmt.Errorf("recalc totals: %w", err)
	}

	if err := r.syncAddonBookingServices(ctx, tx, bookingID, invoiceID); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}

	return r.GetByBookingID(ctx, bookingID)
}

// ReplaceItemsAsTechnician atomically clears all existing line items and
// re-inserts the given list submitted by a technician. Unlike ReplaceItems,
// the technician never controls price: items whose ID matches an existing
// row keep that row's current unit_price, and new items are inserted with
// the unset-price sentinel for the shop owner to fill in later. Discount is
// untouched. Only allowed while the booking is in "checking" status.
func (r *repository) ReplaceItemsAsTechnician(ctx context.Context, bookingID uuid.UUID, items []TechnicianReplaceItemInput) (*Invoice, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	var invoiceID uuid.UUID
	var invoiceStatus, bookingStatus string
	if err := tx.QueryRow(ctx, `
		SELECT i.id, i.status::text, b.status::text
		FROM invoices i
		JOIN bookings b ON b.id = i.booking_id
		WHERE i.booking_id = $1
	`, bookingID).Scan(&invoiceID, &invoiceStatus, &bookingStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInvoiceNotFound
		}
		return nil, fmt.Errorf("get invoice for technician mutate: %w", err)
	}
	if invoiceStatus == "finalized" {
		return nil, ErrFinalized
	}
	if bookingStatus != "checking" {
		return nil, ErrNotEditableByTechnician
	}

	existingPrices := map[uuid.UUID]string{}
	rows, err := tx.Query(ctx, `SELECT id, unit_price::text FROM invoice_items WHERE invoice_id = $1`, invoiceID)
	if err != nil {
		return nil, fmt.Errorf("fetch existing item prices: %w", err)
	}
	for rows.Next() {
		var id uuid.UUID
		var price string
		if err := rows.Scan(&id, &price); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan existing item price: %w", err)
		}
		existingPrices[id] = price
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("fetch existing item prices: %w", err)
	}

	if _, err := tx.Exec(ctx, "DELETE FROM invoice_items WHERE invoice_id = $1", invoiceID); err != nil {
		return nil, fmt.Errorf("clear items: %w", err)
	}

	for sortOrder, item := range items {
		price := fmt.Sprintf("%d", unsetUnitPrice)
		if item.ID != nil {
			if existingPrice, ok := existingPrices[*item.ID]; ok {
				price = existingPrice
			}
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO invoice_items (invoice_id, name, quantity, unit_price, sort_order)
			VALUES ($1, $2, $3, $4, $5)
		`, invoiceID, item.Name, item.Quantity, price, sortOrder+1); err != nil {
			return nil, fmt.Errorf("insert item: %w", err)
		}
	}

	if err := r.recalcTotals(ctx, tx, invoiceID); err != nil {
		return nil, fmt.Errorf("recalc totals: %w", err)
	}

	if err := r.syncAddonBookingServices(ctx, tx, bookingID, invoiceID); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}

	return r.GetByBookingID(ctx, bookingID)
}

// FinalizeInvoice marks the invoice as finalized (booking must be completed).
func (r *repository) FinalizeInvoice(ctx context.Context, bookingID uuid.UUID) (*Invoice, error) {
	// Check booking status and invoice status in one query.
	var invoiceID uuid.UUID
	var invoiceStatus, bookingStatus string
	if err := r.pool.QueryRow(ctx, `
		SELECT i.id, i.status::text, b.status::text
		FROM invoices i
		JOIN bookings b ON b.id = i.booking_id
		WHERE i.booking_id = $1
	`, bookingID).Scan(&invoiceID, &invoiceStatus, &bookingStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInvoiceNotFound
		}
		return nil, fmt.Errorf("get invoice for finalize: %w", err)
	}
	if invoiceStatus == "finalized" {
		return nil, ErrFinalized
	}
	allowed := map[string]bool{"checking": true, "repairing": true, "completed": true}
	if !allowed[bookingStatus] {
		return nil, ErrNotCompleted
	}

	var hasUnpriced bool
	if err := r.pool.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM invoice_items WHERE invoice_id = $1 AND unit_price < 0)
	`, invoiceID).Scan(&hasUnpriced); err != nil {
		return nil, fmt.Errorf("check unpriced items: %w", err)
	}
	if hasUnpriced {
		return nil, ErrUnpricedItems
	}

	var inv Invoice
	if err := r.pool.QueryRow(ctx, `
		UPDATE invoices SET status = 'finalized', updated_at = NOW()
		WHERE id = $1
		RETURNING id, code, booking_id, subtotal::text, discount::text, total::text, status::text, created_at, updated_at
	`, invoiceID).Scan(
		&inv.ID, &inv.Code, &inv.BookingID,
		&inv.Subtotal, &inv.Discount, &inv.Total,
		&inv.Status, &inv.CreatedAt, &inv.UpdatedAt,
	); err != nil {
		return nil, fmt.Errorf("finalize invoice: %w", err)
	}

	items, err := r.fetchItems(ctx, inv.ID)
	if err != nil {
		return nil, err
	}
	inv.Items = items
	return &inv, nil
}

// GetNotifyParties fetches the customer, shop owner, and assigned technician
// user IDs for a booking, for fanning out invoice notifications/emails.
func (r *repository) GetNotifyParties(ctx context.Context, bookingID uuid.UUID) (NotifyParties, error) {
	var p NotifyParties
	if err := r.pool.QueryRow(ctx, `
		SELECT b.customer_id, s.owner_id, b.code, s.name
		FROM bookings b
		JOIN shops s ON s.id = b.shop_id
		WHERE b.id = $1
	`, bookingID).Scan(&p.CustomerID, &p.OwnerUserID, &p.Code, &p.ShopName); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return p, ErrInvoiceNotFound
		}
		return p, fmt.Errorf("get notify parties: %w", err)
	}

	rows, err := r.pool.Query(ctx, `
		SELECT t.user_id FROM booking_assignments ba
		JOIN technicians t ON t.id = ba.technician_id
		WHERE ba.booking_id = $1
	`, bookingID)
	if err != nil {
		return p, fmt.Errorf("get assigned technicians: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var techUserID uuid.UUID
		if err := rows.Scan(&techUserID); err != nil {
			return p, fmt.Errorf("scan technician user id: %w", err)
		}
		p.TechnicianUserIDs = append(p.TechnicianUserIDs, techUserID)
	}
	return p, rows.Err()
}

// GetUserNameAndEmail fetches a user's email and full name by user ID.
func (r *repository) GetUserNameAndEmail(ctx context.Context, userID uuid.UUID) (string, string, error) {
	user, err := sqlc.New(r.pool).GetUserByID(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrInvoiceNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("get user: %w", err)
	}
	return user.Email.String, user.FullName, nil
}

// CreateNotification persists a notification row for the notifications page
// / unread count. Paired with Hub.Publish (live SSE push) in service.notify.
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
