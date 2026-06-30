// Command loadtest-tokens reads the manifest produced by loadtest-seed and
// mints real access-token JWTs for every seeded user via the same
// auth.GenerateAccessToken used by the actual login handlers, then writes
// one CSV per JMeter scenario. This is what lets JMeter authenticate as 100
// concurrent users without driving Google OAuth or a login endpoint at all.
//
// Tokens are minted with a longer TTL than production (-ttl, default 4h) so
// they don't expire while a test plan is still being built or run.
package main

import (
	"encoding/csv"
	"encoding/json"
	"flag"
	"log"
	"os"
	"time"

	"github.com/google/uuid"

	"github.com/ChanreachTry/mending-backend/internal/auth"
	"github.com/ChanreachTry/mending-backend/internal/config"
)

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
	manifestPath := flag.String("manifest", "loadtest/manifest.json", "manifest produced by loadtest-seed")
	outDir := flag.String("out", "loadtest/csv", "directory to write JMeter CSV files into")
	ttl := flag.Duration("ttl", 4*time.Hour, "access token lifetime — keep this longer than how long your JMeter run/setup will take")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	raw, err := os.ReadFile(*manifestPath)
	if err != nil {
		log.Fatalf("read manifest: %v", err)
	}
	var m manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		log.Fatalf("parse manifest: %v", err)
	}

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		log.Fatalf("create output dir: %v", err)
	}

	mint := func(userID, email, role string) (string, error) {
		id, err := uuid.Parse(userID)
		if err != nil {
			return "", err
		}
		return auth.GenerateAccessToken(cfg.Auth.JWTSecret, *ttl, id, email, role, true)
	}

	// discover.csv: customers browsing shops — GET /api/v1/shop/discover
	if err := writeCSV(*outDir+"/discover.csv", []string{"access_token"}, len(m.Customers), func(i int) ([]string, error) {
		u := m.Customers[i]
		token, err := mint(u.UserID, u.Email, "customer")
		return []string{token}, err
	}); err != nil {
		log.Fatalf("write discover.csv: %v", err)
	}

	// create_booking.csv: customers booking against an active shop's first
	// service — POST /api/v1/bookings. Offset by 1 so a customer never
	// books the same shop the seed step already gave them a pending
	// booking at (same index there would trip ErrTooManyPendingBookings).
	if err := writeCSV(*outDir+"/create_booking.csv", []string{"access_token", "shop_id", "service_id"}, len(m.Customers), func(i int) ([]string, error) {
		u := m.Customers[i]
		owner := m.ShopOwnersActive[(i+1)%len(m.ShopOwnersActive)]
		token, err := mint(u.UserID, u.Email, "customer")
		return []string{token, owner.ShopID, owner.ServiceIDs[0]}, err
	}); err != nil {
		log.Fatalf("write create_booking.csv: %v", err)
	}

	// registration.csv: fresh shop owners with no shop yet — POST /api/v1/shop/onboarding
	if err := writeCSV(*outDir+"/registration.csv", []string{"access_token"}, len(m.ShopOwnersFresh), func(i int) ([]string, error) {
		u := m.ShopOwnersFresh[i]
		token, err := mint(u.UserID, u.Email, "shop_owner")
		return []string{token}, err
	}); err != nil {
		log.Fatalf("write registration.csv: %v", err)
	}

	// approve_booking.csv: each active shop owner confirming the pending
	// booking under their own shop — POST /api/v1/shop/bookings/:id/confirm
	if err := writeCSV(*outDir+"/approve_booking.csv", []string{"access_token", "booking_id"}, len(m.ShopOwnersActive), func(i int) ([]string, error) {
		o := m.ShopOwnersActive[i]
		token, err := mint(o.UserID, o.Email, "shop_owner")
		return []string{token, o.PendingBookingID}, err
	}); err != nil {
		log.Fatalf("write approve_booking.csv: %v", err)
	}

	// update_task.csv: each technician advancing their assigned booking —
	// PATCH /api/v1/tasks/:id/status (body: {"status":"on_the_way"} is the
	// only valid first transition from "assigned")
	if err := writeCSV(*outDir+"/update_task.csv", []string{"access_token", "booking_id"}, len(m.Technicians), func(i int) ([]string, error) {
		t := m.Technicians[i]
		token, err := mint(t.UserID, t.Email, "technician")
		return []string{token, t.AssignedBookingID}, err
	}); err != nil {
		log.Fatalf("write update_task.csv: %v", err)
	}

	log.Printf("wrote 5 CSVs to %s (token TTL %s)", *outDir, *ttl)
	log.Println(`each row's "access_token" must be sent as cookie "access_token=<value>" (e.g. via an HTTP Header Manager: Cookie: access_token=${access_token}) — not as a Bearer header.`)
	if len(m.Categories) > 0 {
		log.Printf("registration.csv has no category_id column since it's the same for every thread — use one fixed category_id in your onboarding JSON body, e.g. %s (%s)", m.Categories[0].ID, m.Categories[0].Name)
	}
}

func writeCSV(path string, header []string, n int, row func(i int) ([]string, error)) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()

	w := csv.NewWriter(f)
	if err := w.Write(header); err != nil {
		return err
	}
	for i := 0; i < n; i++ {
		rec, err := row(i)
		if err != nil {
			return err
		}
		if err := w.Write(rec); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}
