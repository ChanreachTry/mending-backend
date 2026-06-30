// Command loadtest-cleanup deletes every row created by loadtest-seed,
// identified by username prefix. Bookings are deleted first (cascading
// booking_services/booking_assignments/booking_status_logs) so that the
// RESTRICT foreign key from booking_assignments to technicians never blocks
// the user deletion that follows; deleting users then cascades their shops,
// services, technicians, and any remaining bookings.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/url"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"
)

type envConfig struct {
	DatabaseURL string `env:"DATABASE_URL,required"`
}

func main() {
	prefix := flag.String("prefix", "loadtest", "username prefix to delete (must match the -prefix used with loadtest-seed)")
	yes := flag.Bool("yes", false, "actually delete (omit to dry-run and just show the target DSN + row counts)")
	flag.Parse()

	_ = godotenv.Load()
	var cfg envConfig
	if err := env.Parse(&cfg); err != nil {
		log.Fatalf("parse config: %v", err)
	}

	fmt.Printf("target database: %s\n", redactDSN(cfg.DatabaseURL))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	conn, err := pgx.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect to database: %v", err)
	}
	defer conn.Close(ctx)

	like := *prefix + "_%"
	var userCount int
	if err := conn.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE username LIKE $1`, like).Scan(&userCount); err != nil {
		log.Fatalf("count users: %v", err)
	}
	fmt.Printf("found %d users matching prefix %q\n", userCount, *prefix)

	if !*yes {
		fmt.Println("dry run only — pass -yes to actually delete this data")
		return
	}
	if userCount == 0 {
		fmt.Println("nothing to delete")
		return
	}

	tx, err := conn.Begin(ctx)
	if err != nil {
		log.Fatalf("begin transaction: %v", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	bookingsTag, err := tx.Exec(ctx, `
		DELETE FROM bookings
		WHERE customer_id IN (SELECT id FROM users WHERE username LIKE $1)
		   OR shop_id IN (SELECT id FROM shops WHERE owner_id IN (SELECT id FROM users WHERE username LIKE $1))
	`, like)
	if err != nil {
		log.Fatalf("delete bookings: %v", err)
	}

	usersTag, err := tx.Exec(ctx, `DELETE FROM users WHERE username LIKE $1`, like)
	if err != nil {
		log.Fatalf("delete users: %v", err)
	}

	if err := tx.Commit(ctx); err != nil {
		log.Fatalf("commit: %v", err)
	}

	fmt.Printf("deleted %d bookings, %d users (cascaded shops/services/technicians/etc.)\n", bookingsTag.RowsAffected(), usersTag.RowsAffected())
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
