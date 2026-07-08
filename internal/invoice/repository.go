package invoice

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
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
	GetVerifiedTechnicianEmails(ctx context.Context, technicianUserIDs []uuid.UUID) ([]string, error)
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
		SELECT ii.id, ii.invoice_id, ii.name, ii.quantity, ii.unit_price::text, ii.sort_order,
		       ii.booking_service_id, COALESCE(bs.is_addon, true) AS is_addon,
		       COALESCE(bs.status = 'cancelled', false) AS is_cancelled,
		       ii.created_at, ii.updated_at
		FROM invoice_items ii
		LEFT JOIN booking_services bs ON bs.id = ii.booking_service_id
		WHERE ii.invoice_id = $1
		ORDER BY ii.sort_order, ii.created_at
	`, invoiceID)
	if err != nil {
		return nil, fmt.Errorf("fetch items: %w", err)
	}
	defer rows.Close()

	items := []InvoiceItem{}
	for rows.Next() {
		var it InvoiceItem
		var bookingServiceID pgtype.UUID
		if err := rows.Scan(
			&it.ID, &it.InvoiceID, &it.Name,
			&it.Quantity, &it.UnitPrice, &it.SortOrder,
			&bookingServiceID, &it.IsAddon, &it.IsCancelled,
			&it.CreatedAt, &it.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan item: %w", err)
		}
		if bookingServiceID.Valid {
			id := uuid.UUID(bookingServiceID.Bytes)
			it.BookingServiceID = &id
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

// recalcTotals recomputes subtotal and total from all remaining, non-cancelled
// items within a transaction. Cancelled original services stay as visible
// invoice_items rows but no longer contribute to what's billed.
func (r *repository) recalcTotals(ctx context.Context, tx pgx.Tx, invoiceID uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		WITH new_sub AS (
			SELECT COALESCE(SUM(GREATEST(ii.unit_price, 0) * ii.quantity), 0) AS sub
			FROM invoice_items ii
			LEFT JOIN booking_services bs ON bs.id = ii.booking_service_id
			WHERE ii.invoice_id = $1 AND COALESCE(bs.status = 'cancelled', false) = false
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

// existingInvoiceItemRow is one pre-existing invoice_items row, along with
// its linked booking_services row's addon/cancelled state, fetched before a
// replace so removed/kept lines can be diffed and their linked
// booking_service resolved.
type existingInvoiceItemRow struct {
	unitPrice        string
	bookingServiceID *uuid.UUID
	isAddon          bool
	isCancelled      bool
}

// replaceItemLine is a normalized line item for replaceInvoiceItems, after
// the owner/technician-specific input types have been reduced to a common
// shape. unitPrice is nil for a technician submission (which never sets
// price): the price is preserved from the matching existing row, or set to
// the unset-price sentinel for a brand new line.
type replaceItemLine struct {
	id        *uuid.UUID
	name      string
	quantity  int
	unitPrice *float64
}

// replaceInvoiceItems is the shared core of ReplaceItems/ReplaceItemsAsTechnician.
// Unlike a naive "delete everything, reinsert the submitted list" approach,
// existing rows are updated in place and only truly-new lines are inserted,
// so that a cancelled original's invoice_items row can be left in place as a
// permanent (until re-added) record rather than disappearing. It diffs the
// submitted line list against what's currently on the invoice, then:
//   - removed lines linked to an addon booking_service: hard-deletes both
//     that row and the booking_services row (an addon was never part of the
//     customer's original request, so there's nothing worth preserving).
//   - removed lines linked to an original (non-addon) booking_service: sets
//     that row's status to 'cancelled' and leaves the invoice_items row
//     completely untouched, so it keeps showing (excluded from the
//     subtotal by recalcTotals) as a visible record of what was originally
//     requested and later waived. Rejected outright (before any mutation) if
//     actorIsTechnician, since only the shop owner may cancel an original.
//   - brand new lines: get their own new addon booking_services row created
//     (estimated_duration left NULL — there's no estimate for ad-hoc work).
//   - kept lines: the existing invoice_items row is updated (not
//     replaced) so its identity/history is preserved. If linked to an addon,
//     that booking_services row's name/quantity are kept in sync. If linked
//     to a previously-cancelled original (i.e. the owner is undoing a
//     cancellation), that booking_services row is reactivated to 'pending' —
//     also owner-only.
//
// Must be called inside an open transaction, before recalcTotals.
func (r *repository) replaceInvoiceItems(
	ctx context.Context,
	tx pgx.Tx,
	bookingID, invoiceID uuid.UUID,
	lines []replaceItemLine,
	actorIsTechnician bool,
) error {
	var maxSortOrder int
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(sort_order), 0) FROM invoice_items WHERE invoice_id = $1
	`, invoiceID).Scan(&maxSortOrder); err != nil {
		return fmt.Errorf("fetch max sort order: %w", err)
	}

	existing := map[uuid.UUID]existingInvoiceItemRow{}
	rows, err := tx.Query(ctx, `
		SELECT ii.id, ii.unit_price::text, ii.booking_service_id,
		       COALESCE(bs.is_addon, true), COALESCE(bs.status = 'cancelled', false)
		FROM invoice_items ii
		LEFT JOIN booking_services bs ON bs.id = ii.booking_service_id
		WHERE ii.invoice_id = $1
	`, invoiceID)
	if err != nil {
		return fmt.Errorf("fetch existing items: %w", err)
	}
	for rows.Next() {
		var id uuid.UUID
		var row existingInvoiceItemRow
		var bookingServiceID pgtype.UUID
		if err := rows.Scan(&id, &row.unitPrice, &bookingServiceID, &row.isAddon, &row.isCancelled); err != nil {
			rows.Close()
			return fmt.Errorf("scan existing item: %w", err)
		}
		if bookingServiceID.Valid {
			bsID := uuid.UUID(bookingServiceID.Bytes)
			row.bookingServiceID = &bsID
		}
		existing[id] = row
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("fetch existing items: %w", err)
	}

	keptIDs := map[uuid.UUID]bool{}
	for _, line := range lines {
		if line.id != nil {
			if _, ok := existing[*line.id]; ok {
				keptIDs[*line.id] = true
			}
		}
	}

	// Validate before mutating anything: a technician cancelling or
	// reactivating an original service should reject the whole save, not
	// silently apply everything else.
	for id, row := range existing {
		if row.isAddon || !actorIsTechnician {
			continue
		}
		newlyRemoved := !keptIDs[id] && !row.isCancelled
		reactivated := keptIDs[id] && row.isCancelled
		if newlyRemoved || reactivated {
			return ErrCannotRemoveOriginalService
		}
	}

	// Removed lines: hard-delete addons, cancel (but keep visible) originals.
	for id, row := range existing {
		if keptIDs[id] || row.bookingServiceID == nil {
			continue
		}
		if row.isAddon {
			if _, err := tx.Exec(ctx, `DELETE FROM invoice_items WHERE id = $1`, id); err != nil {
				return fmt.Errorf("delete addon item: %w", err)
			}
			if _, err := tx.Exec(ctx, `DELETE FROM booking_services WHERE id = $1`, *row.bookingServiceID); err != nil {
				return fmt.Errorf("delete addon booking service: %w", err)
			}
		} else if !row.isCancelled {
			if _, err := tx.Exec(ctx, `UPDATE booking_services SET status = 'cancelled' WHERE id = $1`, *row.bookingServiceID); err != nil {
				return fmt.Errorf("cancel booking service: %w", err)
			}
		}
	}

	// Kept/new lines: update existing rows in place (preserving their current
	// sort_order, since there's no reordering UI and renumbering them here
	// would collide with untouched cancelled rows' sort_order and let
	// created_at tie-breaking silently reshuffle the display order), insert
	// genuinely new ones appended after everything else.
	for _, line := range lines {
		existingRow, wasExisting := existingInvoiceItemRow{}, false
		if line.id != nil {
			if row, ok := existing[*line.id]; ok {
				existingRow, wasExisting = row, true
			}
		}

		if wasExisting {
			price := existingRow.unitPrice
			if line.unitPrice != nil {
				price = fmt.Sprintf("%.2f", *line.unitPrice)
			}
			if _, err := tx.Exec(ctx, `
				UPDATE invoice_items SET name = $1, quantity = $2, unit_price = $3
				WHERE id = $4
			`, line.name, line.quantity, price, *line.id); err != nil {
				return fmt.Errorf("update item: %w", err)
			}
			if existingRow.bookingServiceID != nil {
				if existingRow.isAddon {
					if _, err := tx.Exec(ctx, `
						UPDATE booking_services SET service_name = $1, quantity = $2 WHERE id = $3
					`, line.name, line.quantity, *existingRow.bookingServiceID); err != nil {
						return fmt.Errorf("sync addon booking service: %w", err)
					}
				} else if existingRow.isCancelled {
					if _, err := tx.Exec(ctx, `
						UPDATE booking_services SET status = 'pending' WHERE id = $1
					`, *existingRow.bookingServiceID); err != nil {
						return fmt.Errorf("reactivate booking service: %w", err)
					}
				}
			}
			continue
		}

		addonPrice := 0.0
		if line.unitPrice != nil {
			addonPrice = math.Max(*line.unitPrice, 0)
		}
		var newBookingServiceID uuid.UUID
		if err := tx.QueryRow(ctx, `
			INSERT INTO booking_services
			    (booking_id, service_name, pricing_mode, min_price, service_type, quantity, estimated_duration, is_addon)
			VALUES ($1, $2, 'fixed'::pricing_mode, $3, 'repair'::service_type, $4, NULL, true)
			RETURNING id
		`, bookingID, line.name, addonPrice, line.quantity).Scan(&newBookingServiceID); err != nil {
			return fmt.Errorf("insert addon booking service: %w", err)
		}

		price := fmt.Sprintf("%d", unsetUnitPrice)
		if line.unitPrice != nil {
			price = fmt.Sprintf("%.2f", *line.unitPrice)
		}
		maxSortOrder++
		if _, err := tx.Exec(ctx, `
			INSERT INTO invoice_items (invoice_id, name, quantity, unit_price, sort_order, booking_service_id)
			VALUES ($1, $2, $3, $4, $5, $6)
		`, invoiceID, line.name, line.quantity, price, maxSortOrder, newBookingServiceID); err != nil {
			return fmt.Errorf("insert item: %w", err)
		}
	}

	return nil
}

// ReplaceItems atomically diffs and replaces the invoice's line items, sets
// the discount, and recalculates totals — used by the shop-owner invoice
// editor, which always submits its full draft rather than diffing individual
// line changes itself.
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

	lines := make([]replaceItemLine, len(items))
	for i, item := range items {
		unitPrice := item.UnitPrice
		lines[i] = replaceItemLine{id: item.ID, name: item.Name, quantity: item.Quantity, unitPrice: &unitPrice}
	}
	if err := r.replaceInvoiceItems(ctx, tx, bookingID, invoiceID, lines, false); err != nil {
		return nil, err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE invoices SET discount = $2, updated_at = NOW() WHERE id = $1
	`, invoiceID, discount); err != nil {
		return nil, fmt.Errorf("update discount: %w", err)
	}

	if err := r.recalcTotals(ctx, tx, invoiceID); err != nil {
		return nil, fmt.Errorf("recalc totals: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}

	return r.GetByBookingID(ctx, bookingID)
}

// ReplaceItemsAsTechnician atomically diffs and replaces the invoice's line
// items submitted by a technician. Unlike ReplaceItems, the technician never
// controls price (kept items preserve their current price, new items get the
// unset-price sentinel for the shop owner to fill in), can't remove an
// original service (only addons), and never touches discount. Only allowed
// while the booking is in "checking" status.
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

	lines := make([]replaceItemLine, len(items))
	for i, item := range items {
		lines[i] = replaceItemLine{id: item.ID, name: item.Name, quantity: item.Quantity}
	}
	if err := r.replaceInvoiceItems(ctx, tx, bookingID, invoiceID, lines, true); err != nil {
		return nil, err
	}

	if err := r.recalcTotals(ctx, tx, invoiceID); err != nil {
		return nil, fmt.Errorf("recalc totals: %w", err)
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

// GetVerifiedTechnicianEmails returns the email addresses of whichever users
// in technicianUserIDs have a non-empty, verified email on file — technician
// notification emails are opt-in-by-verification, unlike customer emails
// which are always sent to whatever address is on the account.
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
