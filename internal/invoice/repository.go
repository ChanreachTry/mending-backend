package invoice

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository interface {
	GetByBookingID(ctx context.Context, bookingID uuid.UUID) (*Invoice, error)
	AuthorizeModify(ctx context.Context, userID, bookingID uuid.UUID) error
	VerifyOwner(ctx context.Context, userID, bookingID uuid.UUID) error
	AddItem(ctx context.Context, bookingID uuid.UUID, input AddItemInput) (*InvoiceItem, error)
	EditItem(ctx context.Context, bookingID, itemID uuid.UUID, input EditItemInput) (*InvoiceItem, error)
	RemoveItem(ctx context.Context, bookingID, itemID uuid.UUID) error
	UpdateDiscount(ctx context.Context, bookingID uuid.UUID, discount float64) (*Invoice, error)
	FinalizeInvoice(ctx context.Context, bookingID uuid.UUID) (*Invoice, error)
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

// AuthorizeModify checks that userID is either the shop owner or the assigned technician for this booking.
func (r *repository) AuthorizeModify(ctx context.Context, userID, bookingID uuid.UUID) error {
	var authorized bool
	err := r.pool.QueryRow(ctx, `
		SELECT
			EXISTS(
				SELECT 1 FROM bookings b
				JOIN shops s ON s.id = b.shop_id
				WHERE b.id = $1 AND s.owner_id = $2
			)
			OR EXISTS(
				SELECT 1 FROM booking_assignments ba
				JOIN technicians t ON t.id = ba.technician_id
				WHERE ba.booking_id = $1 AND t.user_id = $2
			)
	`, bookingID, userID).Scan(&authorized)
	if err != nil {
		return fmt.Errorf("authorize modify: %w", err)
	}
	if !authorized {
		return ErrForbidden
	}
	return nil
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
			SELECT COALESCE(SUM(unit_price * quantity), 0) AS sub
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

// AddItem inserts a new line item and recalculates invoice totals.
func (r *repository) AddItem(ctx context.Context, bookingID uuid.UUID, input AddItemInput) (*InvoiceItem, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	invoiceID, err := r.getInvoiceForMutate(ctx, tx, bookingID)
	if err != nil {
		return nil, err
	}

	// Determine sort_order: use provided value or max+1.
	sortOrder := 0
	if input.SortOrder != nil {
		sortOrder = *input.SortOrder
	} else {
		_ = tx.QueryRow(ctx, `
			SELECT COALESCE(MAX(sort_order), 0) + 1 FROM invoice_items WHERE invoice_id = $1
		`, invoiceID).Scan(&sortOrder)
	}

	var it InvoiceItem
	if err := tx.QueryRow(ctx, `
		INSERT INTO invoice_items (invoice_id, name, quantity, unit_price, sort_order)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, invoice_id, name, quantity, unit_price::text, sort_order, created_at, updated_at
	`, invoiceID, input.Name, input.Quantity, input.UnitPrice, sortOrder).Scan(
		&it.ID, &it.InvoiceID, &it.Name,
		&it.Quantity, &it.UnitPrice, &it.SortOrder, &it.CreatedAt, &it.UpdatedAt,
	); err != nil {
		return nil, fmt.Errorf("insert item: %w", err)
	}

	if err := r.recalcTotals(ctx, tx, invoiceID); err != nil {
		return nil, fmt.Errorf("recalc totals: %w", err)
	}
	return &it, tx.Commit(ctx)
}

// EditItem updates an existing active line item and recalculates invoice totals.
func (r *repository) EditItem(ctx context.Context, bookingID, itemID uuid.UUID, input EditItemInput) (*InvoiceItem, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	invoiceID, err := r.getInvoiceForMutate(ctx, tx, bookingID)
	if err != nil {
		return nil, err
	}

	// Fetch current item values.
	var cur InvoiceItem
	if err := tx.QueryRow(ctx, `
		SELECT id, invoice_id, name, quantity, unit_price::text, sort_order, created_at, updated_at
		FROM invoice_items
		WHERE id = $1 AND invoice_id = $2
	`, itemID, invoiceID).Scan(
		&cur.ID, &cur.InvoiceID, &cur.Name,
		&cur.Quantity, &cur.UnitPrice, &cur.SortOrder, &cur.CreatedAt, &cur.UpdatedAt,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrItemNotFound
		}
		return nil, fmt.Errorf("fetch item: %w", err)
	}

	// Apply overrides.
	if input.Name != nil {
		cur.Name = *input.Name
	}
	if input.Quantity != nil {
		cur.Quantity = *input.Quantity
	}
	unitPrice := cur.UnitPrice
	if input.UnitPrice != nil {
		unitPrice = fmt.Sprintf("%f", *input.UnitPrice)
	}
	if input.SortOrder != nil {
		cur.SortOrder = *input.SortOrder
	}

	var updated InvoiceItem
	if err := tx.QueryRow(ctx, `
		UPDATE invoice_items
		SET name = $3, quantity = $4, unit_price = $5, sort_order = $6, updated_at = NOW()
		WHERE id = $1 AND invoice_id = $2
		RETURNING id, invoice_id, name, quantity, unit_price::text, sort_order, created_at, updated_at
	`, itemID, invoiceID, cur.Name, cur.Quantity, unitPrice, cur.SortOrder).Scan(
		&updated.ID, &updated.InvoiceID, &updated.Name,
		&updated.Quantity, &updated.UnitPrice, &updated.SortOrder, &updated.CreatedAt, &updated.UpdatedAt,
	); err != nil {
		return nil, fmt.Errorf("update item: %w", err)
	}

	if err := r.recalcTotals(ctx, tx, invoiceID); err != nil {
		return nil, fmt.Errorf("recalc totals: %w", err)
	}
	return &updated, tx.Commit(ctx)
}

// RemoveItem hard-deletes a line item and recalculates invoice totals.
func (r *repository) RemoveItem(ctx context.Context, bookingID, itemID uuid.UUID) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	invoiceID, err := r.getInvoiceForMutate(ctx, tx, bookingID)
	if err != nil {
		return err
	}

	tag, err := tx.Exec(ctx,
		"DELETE FROM invoice_items WHERE id = $1 AND invoice_id = $2",
		itemID, invoiceID,
	)
	if err != nil {
		return fmt.Errorf("delete item: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrItemNotFound
	}

	if err := r.recalcTotals(ctx, tx, invoiceID); err != nil {
		return fmt.Errorf("recalc totals: %w", err)
	}
	return tx.Commit(ctx)
}

// UpdateDiscount sets the discount on the invoice and recalculates total.
func (r *repository) UpdateDiscount(ctx context.Context, bookingID uuid.UUID, discount float64) (*Invoice, error) {
	invoiceID, err := r.getInvoiceForMutate(ctx, nil, bookingID)
	if err != nil {
		return nil, err
	}

	var inv Invoice
	if err := r.pool.QueryRow(ctx, `
		UPDATE invoices SET
			discount   = $2,
			total      = GREATEST(0, subtotal - $2),
			updated_at = NOW()
		WHERE id = $1
		RETURNING id, code, booking_id, subtotal::text, discount::text, total::text, status::text, created_at, updated_at
	`, invoiceID, discount).Scan(
		&inv.ID, &inv.Code, &inv.BookingID,
		&inv.Subtotal, &inv.Discount, &inv.Total,
		&inv.Status, &inv.CreatedAt, &inv.UpdatedAt,
	); err != nil {
		return nil, fmt.Errorf("update discount: %w", err)
	}

	inv.Items, err = r.fetchItems(ctx, inv.ID)
	if err != nil {
		return nil, err
	}
	return &inv, nil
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
	if bookingStatus != "completed" {
		return nil, ErrNotCompleted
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
