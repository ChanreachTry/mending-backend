// Command loadtest-seed inserts synthetic test data (customers, shop owners
// with approved shops, technicians, and the bookings each load-test scenario
// needs) directly into Postgres, bypassing Google OAuth and the app's HTTP
// layer entirely. It exists because customer/shop_owner accounts have no
// password-login route in this codebase (Google-only), which makes them
// impossible to provision through JMeter directly.
//
// Run with -yes to actually write; without it, it only prints what it would
// do and which database it would connect to.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"sort"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"
)

type envConfig struct {
	DatabaseURL string `env:"DATABASE_URL,required"`
}

type categoryRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type userRef struct {
	UserID string `json:"user_id"`
	Email  string `json:"email"`
}

type shopOwnerRef struct {
	UserID           string   `json:"user_id"`
	Email            string   `json:"email"`
	ShopID           string   `json:"shop_id"`
	ServiceIDs       []string `json:"service_ids"`
	PendingBookingID string   `json:"pending_booking_id"`
}

type technicianRef struct {
	UserID            string `json:"user_id"`
	Email             string `json:"email"`
	ShopID            string `json:"shop_id"`
	AssignedBookingID string `json:"assigned_booking_id"`
}

type manifest struct {
	GeneratedAt      time.Time       `json:"generated_at"`
	Prefix           string          `json:"prefix"`
	Categories       []categoryRef   `json:"categories"`
	Customers        []userRef       `json:"customers"`
	ShopOwnersActive []shopOwnerRef  `json:"shop_owners_active"`
	ShopOwnersFresh  []userRef       `json:"shop_owners_fresh"`
	Technicians      []technicianRef `json:"technicians"`
}

func main() {
	prefix := flag.String("prefix", "loadtest", "username/email/code prefix for every seeded row (also used by loadtest-cleanup)")
	count := flag.Int("count", 100, "number of users to seed per role")
	manifestPath := flag.String("manifest", "loadtest/manifest.json", "where to write the manifest JSON consumed by loadtest-tokens")
	yes := flag.Bool("yes", false, "actually write to the database (omit to dry-run and just show the target DSN)")
	flag.Parse()

	_ = godotenv.Load()
	var cfg envConfig
	if err := env.Parse(&cfg); err != nil {
		log.Fatalf("parse config: %v", err)
	}

	fmt.Printf("target database: %s\n", redactDSN(cfg.DatabaseURL))
	fmt.Printf("will seed %d users per role (customer, shop_owner_active, shop_owner_fresh, technician) with prefix %q\n", *count, *prefix)
	if !*yes {
		fmt.Println("dry run only — pass -yes to actually write this data")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	conn, err := pgx.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect to database: %v", err)
	}
	defer conn.Close(ctx)

	m, err := seedAll(ctx, conn, *prefix, *count)
	if err != nil {
		log.Fatalf("seed: %v", err)
	}

	if err := os.MkdirAll(dirOf(*manifestPath), 0o755); err != nil {
		log.Fatalf("create manifest dir: %v", err)
	}
	f, err := os.Create(*manifestPath)
	if err != nil {
		log.Fatalf("create manifest file: %v", err)
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := enc.Encode(m); err != nil {
		log.Fatalf("write manifest: %v", err)
	}

	fmt.Printf("seeded %d customers, %d active shop owners (+shops/services), %d fresh shop owners, %d technicians\n",
		len(m.Customers), len(m.ShopOwnersActive), len(m.ShopOwnersFresh), len(m.Technicians))
	fmt.Printf("manifest written to %s\n", *manifestPath)
	fmt.Println("next: go run ./cmd/loadtest-tokens to mint JWTs and produce JMeter CSVs")
}

func seedAll(ctx context.Context, conn *pgx.Conn, prefix string, count int) (*manifest, error) {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	cats, err := loadCategories(ctx, tx)
	if err != nil {
		return nil, err
	}
	if len(cats) == 0 {
		return nil, fmt.Errorf("no rows in categories table — run migrations first")
	}

	m := &manifest{GeneratedAt: time.Now().UTC(), Prefix: prefix, Categories: cats}

	for i := 1; i <= count; i++ {
		id, email, err := seedUser(ctx, tx, prefix, "customer", "customer", i)
		if err != nil {
			return nil, fmt.Errorf("customer %d: %w", i, err)
		}
		m.Customers = append(m.Customers, userRef{UserID: id.String(), Email: email})
	}

	for i := 1; i <= count; i++ {
		ownerID, email, err := seedUser(ctx, tx, prefix, "shop_owner", "shop_owner_fresh", i)
		if err != nil {
			return nil, fmt.Errorf("fresh shop owner %d: %w", i, err)
		}
		m.ShopOwnersFresh = append(m.ShopOwnersFresh, userRef{UserID: ownerID.String(), Email: email})
	}

	customerForIdx := func(i int) uuid.UUID {
		id, _ := uuid.Parse(m.Customers[(i-1)%len(m.Customers)].UserID)
		return id
	}

	var technicians []technicianRef
	for i := 1; i <= count; i++ {
		ownerID, ownerEmail, err := seedUser(ctx, tx, prefix, "shop_owner", "shop_owner_active", i)
		if err != nil {
			return nil, fmt.Errorf("active shop owner %d: %w", i, err)
		}

		shopID, serviceIDs, err := seedShop(ctx, tx, ownerID, prefix, i, cats)
		if err != nil {
			return nil, fmt.Errorf("shop for owner %d: %w", i, err)
		}

		technicianUserID, technicianEmail, err := seedUser(ctx, tx, prefix, "technician", "technician", i)
		if err != nil {
			return nil, fmt.Errorf("technician %d: %w", i, err)
		}
		technicianID, err := seedTechnician(ctx, tx, shopID, technicianUserID)
		if err != nil {
			return nil, fmt.Errorf("technician row %d: %w", i, err)
		}

		pendingBookingID, err := seedBooking(ctx, tx, prefix, "P", i, customerForIdx(i), shopID, serviceIDs[0], "pending", nil)
		if err != nil {
			return nil, fmt.Errorf("pending booking %d: %w", i, err)
		}

		assignedBookingID, err := seedBooking(ctx, tx, prefix, "A", i, customerForIdx(i), shopID, serviceIDs[0], "assigned", &technicianID)
		if err != nil {
			return nil, fmt.Errorf("assigned booking %d: %w", i, err)
		}

		m.ShopOwnersActive = append(m.ShopOwnersActive, shopOwnerRef{
			UserID:           ownerID.String(),
			Email:            ownerEmail,
			ShopID:           shopID.String(),
			ServiceIDs:       []string{serviceIDs[0].String(), serviceIDs[1].String()},
			PendingBookingID: pendingBookingID.String(),
		})
		technicians = append(technicians, technicianRef{
			UserID:            technicianUserID.String(),
			Email:             technicianEmail,
			ShopID:            shopID.String(),
			AssignedBookingID: assignedBookingID.String(),
		})
	}
	m.Technicians = technicians

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return m, nil
}

func loadCategories(ctx context.Context, tx pgx.Tx) ([]categoryRef, error) {
	rows, err := tx.Query(ctx, `SELECT id::text, name FROM categories`)
	if err != nil {
		return nil, fmt.Errorf("load categories: %w", err)
	}
	defer rows.Close()

	var cats []categoryRef
	for rows.Next() {
		var c categoryRef
		if err := rows.Scan(&c.ID, &c.Name); err != nil {
			return nil, fmt.Errorf("scan category: %w", err)
		}
		cats = append(cats, c)
	}
	sort.Slice(cats, func(i, j int) bool { return cats[i].Name < cats[j].Name })
	return cats, rows.Err()
}

func seedUser(ctx context.Context, tx pgx.Tx, prefix, roleName, label string, idx int) (uuid.UUID, string, error) {
	username := fmt.Sprintf("%s_%s_%04d", prefix, label, idx)
	email := fmt.Sprintf("%s@test.local", username)
	fullName := fmt.Sprintf("Load Test %s %04d", label, idx)

	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		INSERT INTO users (full_name, username, email, is_email_verified, is_profile_complete)
		VALUES ($1, $2, $3, TRUE, TRUE)
		RETURNING id
	`, fullName, username, email).Scan(&id)
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("insert user: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO user_roles (user_id, role_id)
		SELECT $1, r.id FROM roles r WHERE r.name = $2
	`, id, roleName); err != nil {
		return uuid.Nil, "", fmt.Errorf("assign role %q: %w", roleName, err)
	}

	return id, email, nil
}

func seedShop(ctx context.Context, tx pgx.Tx, ownerID uuid.UUID, prefix string, idx int, cats []categoryRef) (uuid.UUID, [2]uuid.UUID, error) {
	var shopID uuid.UUID
	name := fmt.Sprintf("%s Shop %04d", prefix, idx)
	description := "Seeded shop for JMeter load testing, auto-generated test data."
	lat := 11.5564 + float64(idx%50)*0.001
	lng := 104.9282 + float64(idx/50)*0.001

	err := tx.QueryRow(ctx, `
		INSERT INTO shops (owner_id, name, description, profile_image_url, cover_image_url, address_line, location, status, service_mode)
		VALUES ($1, $2, $3, $4, $5, $6, ST_SetSRID(ST_MakePoint($7, $8), 4326), 'approved', 'both')
		RETURNING id
	`, ownerID, name, description,
		"https://placehold.co/400x400", "https://placehold.co/1200x400",
		"123 Load Test St", lng, lat).Scan(&shopID)
	if err != nil {
		return uuid.Nil, [2]uuid.UUID{}, fmt.Errorf("insert shop: %w", err)
	}

	var serviceIDs [2]uuid.UUID
	usedCats := map[string]bool{}
	for n := range 2 {
		cat := cats[(idx+n)%len(cats)]
		usedCats[cat.ID] = true
		var serviceID uuid.UUID
		err := tx.QueryRow(ctx, `
			INSERT INTO services (shop_id, category_id, name, description, pricing_mode, min_price, service_type, service_mode, estimated_duration)
			VALUES ($1, $2, $3, $4, 'fixed', 20.00, 'repair', 'both', 60)
			RETURNING id
		`, shopID, cat.ID, fmt.Sprintf("Load Test Service %d-%d", idx, n+1), "Seeded service for load testing").Scan(&serviceID)
		if err != nil {
			return uuid.Nil, [2]uuid.UUID{}, fmt.Errorf("insert service: %w", err)
		}
		serviceIDs[n] = serviceID
	}

	for catID := range usedCats {
		if _, err := tx.Exec(ctx, `INSERT INTO shop_categories (shop_id, category_id) VALUES ($1, $2)`, shopID, catID); err != nil {
			return uuid.Nil, [2]uuid.UUID{}, fmt.Errorf("insert shop_category: %w", err)
		}
	}

	phone := fmt.Sprintf("0912%06d", idx)
	if _, err := tx.Exec(ctx, `
		INSERT INTO shop_contacts (shop_id, type, value, sort_order)
		VALUES ($1, 'phone', $2, 1)
	`, shopID, phone); err != nil {
		return uuid.Nil, [2]uuid.UUID{}, fmt.Errorf("insert shop_contact: %w", err)
	}

	for day := range 7 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO shop_operating_hours (shop_id, day_of_week, open_time, close_time, is_closed)
			VALUES ($1, $2, '08:00', '18:00', FALSE)
		`, shopID, day); err != nil {
			return uuid.Nil, [2]uuid.UUID{}, fmt.Errorf("insert operating_hours: %w", err)
		}
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO shop_registrations (shop_id, submitter_id, status, submitted_at, reviewed_at)
		VALUES ($1, $2, 'approved', NOW(), NOW())
	`, shopID, ownerID); err != nil {
		return uuid.Nil, [2]uuid.UUID{}, fmt.Errorf("insert shop_registration: %w", err)
	}

	return shopID, serviceIDs, nil
}

func seedTechnician(ctx context.Context, tx pgx.Tx, shopID, userID uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		INSERT INTO technicians (shop_id, user_id, is_active)
		VALUES ($1, $2, TRUE)
		RETURNING id
	`, shopID, userID).Scan(&id)
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert technician: %w", err)
	}

	// Slot-availability checks (CheckShopSlotAvailable) join technicians to
	// technician_schedules, so a technician with no schedule rows makes
	// every booking slot at their shop look unavailable.
	for day := range 7 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO technician_schedules (technician_id, day_of_week, start_time, end_time, is_off)
			VALUES ($1, $2, '08:00', '18:00', FALSE)
		`, id, day); err != nil {
			return uuid.Nil, fmt.Errorf("insert technician_schedule: %w", err)
		}
	}

	return id, nil
}

// seedBooking creates a booking with the given status. When technicianID is
// non-nil, it also creates the matching booking_assignments row (required
// before the technician update-task-status endpoint will accept transitions
// for this booking).
func seedBooking(ctx context.Context, tx pgx.Tx, prefix, kind string, idx int, customerID, shopID, serviceID uuid.UUID, status string, technicianID *uuid.UUID) (uuid.UUID, error) {
	code := fmt.Sprintf("%s-%s-%04d", prefix, kind, idx)
	if len(code) > 24 {
		code = code[:24]
	}
	phone := fmt.Sprintf("0912%06d", idx)

	var bookingID uuid.UUID
	err := tx.QueryRow(ctx, `
		INSERT INTO bookings (code, customer_id, shop_id, type, status, phone_number, scheduled_time, total_estimated_duration)
		VALUES ($1, $2, $3, 'in_store', $4, $5, NOW() + INTERVAL '2 days', 60)
		RETURNING id
	`, code, customerID, shopID, status, phone).Scan(&bookingID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert booking: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO booking_services (booking_id, service_id, service_name, pricing_mode, min_price, service_type, quantity, estimated_duration, status)
		VALUES ($1, $2, 'Load Test Service', 'fixed', 20.00, 'repair', 1, 60, 'pending')
	`, bookingID, serviceID); err != nil {
		return uuid.Nil, fmt.Errorf("insert booking_service: %w", err)
	}

	if technicianID != nil {
		if _, err := tx.Exec(ctx, `
			INSERT INTO booking_assignments (booking_id, technician_id)
			VALUES ($1, $2)
		`, bookingID, *technicianID); err != nil {
			return uuid.Nil, fmt.Errorf("insert booking_assignment: %w", err)
		}
	}

	return bookingID, nil
}

func redactDSN(dsn string) string {
	u, err := url.Parse(dsn)
	if err != nil {
		return "(unparseable DSN, not printing — check DATABASE_URL)"
	}
	if u.User != nil {
		u.User = url.User(u.User.Username())
	}
	return u.String()
}

func dirOf(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' || path[i] == '\\' {
			return path[:i]
		}
	}
	return "."
}
