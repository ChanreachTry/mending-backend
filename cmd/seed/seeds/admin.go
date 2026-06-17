package seeds

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/crypto/bcrypt"
)

type AdminEntry struct {
	FullName        string `json:"full_name"`
	Username        string `json:"username"`
	Email           string `json:"email"`
	Password        string `json:"password"`
	PhoneNumber     string `json:"phone_number"`
	ProfileImageURL string `json:"profile_image_url"`
}

func nullText(s string) pgtype.Text {
	if s == "" {
		return pgtype.Text{Valid: false}
	}
	return pgtype.Text{String: s, Valid: true}
}

func SeedAdmins(ctx context.Context, conn *pgx.Conn, entries []AdminEntry) error {
	for _, entry := range entries {
		if err := seedAdmin(ctx, conn, entry); err != nil {
			return fmt.Errorf("seed admin %q: %w", entry.Username, err)
		}
		fmt.Printf("admin seeded: %s\n", entry.Username)
	}
	return nil
}

func seedAdmin(ctx context.Context, conn *pgx.Conn, entry AdminEntry) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(entry.Password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}

	tx, err := conn.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	var emailExists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE email = $1)`, entry.Email).Scan(&emailExists); err != nil {
		return fmt.Errorf("check email: %w", err)
	}
	if emailExists {
		return fmt.Errorf("email %q is already registered", entry.Email)
	}

	var usernameExists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE username = $1)`, entry.Username).Scan(&usernameExists); err != nil {
		return fmt.Errorf("check username: %w", err)
	}
	if usernameExists {
		return fmt.Errorf("username %q is already taken", entry.Username)
	}

	if _, err = tx.Exec(ctx, `
		INSERT INTO users (full_name, username, email, phone_number, profile_image_url, is_email_verified, is_profile_complete)
		VALUES ($1, $2, $3, $4, $5, TRUE, FALSE)
	`, entry.FullName, entry.Username, entry.Email, nullText(entry.PhoneNumber), nullText(entry.ProfileImageURL)); err != nil {
		return fmt.Errorf("insert user: %w", err)
	}

	var adminID string
	if err = tx.QueryRow(ctx, `SELECT id::text FROM users WHERE email = $1`, entry.Email).Scan(&adminID); err != nil {
		return fmt.Errorf("get user id: %w", err)
	}

	if _, err = tx.Exec(ctx, `
		INSERT INTO auth_accounts (user_id, provider, provider_user_id, password_hash)
		VALUES ($1::uuid, 'local'::auth_provider, $2::text, $3::text)
	`, adminID, adminID, string(hash)); err != nil {
		return fmt.Errorf("insert auth account: %w", err)
	}

	if _, err = tx.Exec(ctx, `
		INSERT INTO user_roles (user_id, role_id)
		SELECT u.id, r.id FROM users u, roles r
		WHERE u.email = $1 AND r.name = 'admin'
		ON CONFLICT (user_id, role_id) DO NOTHING
	`, entry.Email); err != nil {
		return fmt.Errorf("assign admin role: %w", err)
	}

	return tx.Commit(ctx)
}
