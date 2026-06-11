package main

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"

	"github.com/ChanreachTry/mending-backend/cmd/seed/seeds"
)

type seedConfig struct {
	DatabaseURL   string `env:"DATABASE_URL,required"`
	AdminAccounts string `env:"ADMIN_ACCOUNTS,required"`
}

func main() {
	_ = godotenv.Load()

	var cfg seedConfig
	if err := env.Parse(&cfg); err != nil {
		log.Fatalf("parse config: %v", err)
	}

	var admins []seeds.AdminEntry
	if err := json.Unmarshal([]byte(cfg.AdminAccounts), &admins); err != nil {
		log.Fatalf("parse ADMIN_ACCOUNTS: %v (expected JSON array)", err)
	}
	if len(admins) == 0 {
		log.Fatal("ADMIN_ACCOUNTS must contain at least one entry")
	}

	for i, a := range admins {
		if a.FullName == "" || a.Username == "" || a.Email == "" || a.Password == "" {
			log.Fatalf("ADMIN_ACCOUNTS[%d]: full_name, username, email, and password are required", i)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	conn, err := pgx.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect to database: %v", err)
	}
	defer conn.Close(ctx)

	if err := seeds.SeedAdmins(ctx, conn, admins); err != nil {
		log.Fatalf("seed admins: %v", err)
	}
}
