package technician

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/ChanreachTry/mending-backend/internal/db/sqlc"
)

type Repository interface {
	GetShopState(ctx context.Context, ownerID uuid.UUID) (shopID uuid.UUID, status string, hasShop bool, err error)
	CreateTechnician(ctx context.Context, input CreateTechnicianInput) (*TechnicianInfo, error)
	GetTechnician(ctx context.Context, techID, shopID uuid.UUID) (*TechnicianInfo, error)
	ListTechnicians(ctx context.Context, shopID uuid.UUID) ([]TechnicianInfo, error)
	UpdateTechnician(ctx context.Context, techID, shopID uuid.UUID, input PatchTechnicianInput) error
	DeleteTechnician(ctx context.Context, techID, shopID uuid.UUID) error
	CheckEmailExists(ctx context.Context, email string, excludeUserID uuid.UUID) (bool, error)
}

type repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return &repository{pool: pool}
}

func (r *repository) GetShopState(ctx context.Context, ownerID uuid.UUID) (uuid.UUID, string, bool, error) {
	var shopID uuid.UUID
	var status string
	err := r.pool.QueryRow(ctx,
		"SELECT id, status::text FROM shops WHERE owner_id = $1",
		ownerID,
	).Scan(&shopID, &status)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, "", false, nil
		}
		return uuid.Nil, "", false, fmt.Errorf("get shop state: %w", err)
	}
	return shopID, status, true, nil
}

func (r *repository) CreateTechnician(ctx context.Context, input CreateTechnicianInput) (*TechnicianInfo, error) {
	var usernameExists bool
	if err := r.pool.QueryRow(ctx,
		"SELECT EXISTS(SELECT 1 FROM users WHERE username = $1)", input.Username,
	).Scan(&usernameExists); err != nil {
		return nil, fmt.Errorf("check username: %w", err)
	}
	if usernameExists {
		return nil, ErrUsernameTaken
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(input.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("hash password: %w", err)
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	q := sqlc.New(tx)

	user, err := q.CreateUser(ctx, sqlc.CreateUserParams{
		FullName:          input.FullName,
		Username:          input.Username,
		Email:             pgtype.Text{Valid: false},
		PhoneNumber:       toNullText(input.PhoneNumber),
		ProfileImageUrl:   toNullText(input.ProfileImageURL),
		IsEmailVerified:   false,
		IsProfileComplete: true,
	})
	if err != nil {
		if isUniqueViolation(err, "users_username_key") {
			return nil, ErrUsernameTaken
		}
		if isUniqueViolation(err, "users_email_key") {
			return nil, ErrEmailTaken
		}
		return nil, fmt.Errorf("create user: %w", err)
	}

	if err := q.CreateAuthAccount(ctx, sqlc.CreateAuthAccountParams{
		UserID:         user.ID,
		Provider:       sqlc.AuthProviderLocal,
		ProviderUserID: user.ID.String(),
		PasswordHash:   pgtype.Text{String: string(hash), Valid: true},
	}); err != nil {
		return nil, fmt.Errorf("create auth account: %w", err)
	}

	role, err := q.GetRoleByName(ctx, "technician")
	if err != nil {
		return nil, fmt.Errorf("get technician role: %w", err)
	}
	if err := q.AssignRoleToUser(ctx, sqlc.AssignRoleToUserParams{
		UserID: user.ID,
		RoleID: role.ID,
	}); err != nil {
		return nil, fmt.Errorf("assign technician role: %w", err)
	}

	var techID uuid.UUID
	var createdAt time.Time
	if err := tx.QueryRow(ctx, `
		INSERT INTO technicians (shop_id, user_id) VALUES ($1, $2)
		RETURNING id, created_at
	`, input.ShopID, user.ID).Scan(&techID, &createdAt); err != nil {
		return nil, fmt.Errorf("create technician record: %w", err)
	}

	schedule := make([]ScheduleEntry, 0, len(input.Schedule))
	for _, e := range input.Schedule {
		var startTime, endTime pgtype.Time
		if !e.IsOff {
			var err error
			if startTime, err = parseTime(e.StartTime); err != nil {
				return nil, fmt.Errorf("start_time day %d: %w", e.DayOfWeek, err)
			}
			if endTime, err = parseTime(e.EndTime); err != nil {
				return nil, fmt.Errorf("end_time day %d: %w", e.DayOfWeek, err)
			}
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO technician_schedules (technician_id, day_of_week, is_off, start_time, end_time)
			VALUES ($1, $2, $3, $4, $5)
		`, techID, e.DayOfWeek, e.IsOff, startTime, endTime); err != nil {
			return nil, fmt.Errorf("insert schedule day %d: %w", e.DayOfWeek, err)
		}
		entry := ScheduleEntry{DayOfWeek: e.DayOfWeek, IsOff: e.IsOff}
		if !e.IsOff {
			entry.StartTime = e.StartTime
			entry.EndTime = e.EndTime
		}
		schedule = append(schedule, entry)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit tx: %w", err)
	}

	info := &TechnicianInfo{
		ID:        techID,
		UserID:    user.ID,
		FullName:  user.FullName,
		Username:  user.Username,
		Email:     user.Email.String,
		IsActive:  true,
		Schedule:  schedule,
		CreatedAt: createdAt,
	}
	if user.PhoneNumber.Valid {
		info.PhoneNumber = user.PhoneNumber.String
	}
	if user.ProfileImageUrl.Valid {
		info.ProfileImageURL = user.ProfileImageUrl.String
	}
	return info, nil
}

func (r *repository) GetTechnician(ctx context.Context, techID, shopID uuid.UUID) (*TechnicianInfo, error) {
	var info TechnicianInfo
	var phoneNumber, profileImageURL pgtype.Text
	err := r.pool.QueryRow(ctx, `
		SELECT t.id, t.user_id, u.full_name, u.username,
		       COALESCE(u.email, ''), u.phone_number, u.profile_image_url,
		       t.is_active, t.created_at
		FROM technicians t
		JOIN users u ON u.id = t.user_id
		WHERE t.id = $1 AND t.shop_id = $2
	`, techID, shopID).Scan(
		&info.ID, &info.UserID, &info.FullName, &info.Username,
		&info.Email, &phoneNumber, &profileImageURL,
		&info.IsActive, &info.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrTechnicianNotFound
		}
		return nil, fmt.Errorf("get technician: %w", err)
	}
	if phoneNumber.Valid {
		info.PhoneNumber = phoneNumber.String
	}
	if profileImageURL.Valid {
		info.ProfileImageURL = profileImageURL.String
	}

	info.Schedule = []ScheduleEntry{}
	rows, err := r.pool.Query(ctx, `
		SELECT id, day_of_week, is_off, start_time, end_time
		FROM technician_schedules
		WHERE technician_id = $1
		ORDER BY day_of_week
	`, techID)
	if err != nil {
		return nil, fmt.Errorf("query schedule: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var e ScheduleEntry
		var startTime, endTime pgtype.Time
		if err := rows.Scan(&e.ID, &e.DayOfWeek, &e.IsOff, &startTime, &endTime); err != nil {
			return nil, fmt.Errorf("scan schedule: %w", err)
		}
		if !e.IsOff {
			e.StartTime = formatTime(startTime)
			e.EndTime = formatTime(endTime)
		}
		info.Schedule = append(info.Schedule, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate schedule: %w", err)
	}
	return &info, nil
}

func (r *repository) ListTechnicians(ctx context.Context, shopID uuid.UUID) ([]TechnicianInfo, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT t.id, t.user_id, u.full_name, u.username,
		       COALESCE(u.email, ''), u.phone_number, u.profile_image_url,
		       t.is_active, t.created_at
		FROM technicians t
		JOIN users u ON u.id = t.user_id
		WHERE t.shop_id = $1 AND t.is_active = TRUE
		ORDER BY t.created_at DESC
	`, shopID)
	if err != nil {
		return nil, fmt.Errorf("list technicians: %w", err)
	}
	defer rows.Close()

	items := []TechnicianInfo{}
	for rows.Next() {
		var info TechnicianInfo
		var phoneNumber, profileImageURL pgtype.Text
		if err := rows.Scan(
			&info.ID, &info.UserID, &info.FullName, &info.Username,
			&info.Email, &phoneNumber, &profileImageURL,
			&info.IsActive, &info.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan technician: %w", err)
		}
		if phoneNumber.Valid {
			info.PhoneNumber = phoneNumber.String
		}
		if profileImageURL.Valid {
			info.ProfileImageURL = profileImageURL.String
		}
		items = append(items, info)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate technicians: %w", err)
	}
	return items, nil
}

func (r *repository) UpdateTechnician(ctx context.Context, techID, shopID uuid.UUID, input PatchTechnicianInput) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	var userID uuid.UUID
	if err := tx.QueryRow(ctx,
		"SELECT user_id FROM technicians WHERE id = $1 AND shop_id = $2 AND is_active = TRUE",
		techID, shopID,
	).Scan(&userID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTechnicianNotFound
		}
		return fmt.Errorf("get technician: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE users
		SET
			full_name         = COALESCE($1, full_name),
			username          = COALESCE($2, username),
			phone_number      = COALESCE($3, phone_number),
			profile_image_url = COALESCE($4, profile_image_url),
			updated_at        = NOW()
		WHERE id = $5
	`, input.FullName, input.Username, input.PhoneNumber, input.ProfileImageURL, userID); err != nil {
		if isUniqueViolation(err, "users_username_key") {
			return ErrUsernameTaken
		}
		return fmt.Errorf("update user: %w", err)
	}

	if input.Password != nil {
		hash, err := bcrypt.GenerateFromPassword([]byte(*input.Password), bcrypt.DefaultCost)
		if err != nil {
			return fmt.Errorf("hash password: %w", err)
		}
		if _, err := tx.Exec(ctx,
			"UPDATE auth_accounts SET password_hash = $1 WHERE user_id = $2 AND provider = 'local'",
			string(hash), userID,
		); err != nil {
			return fmt.Errorf("update password: %w", err)
		}
	}

	if input.Schedule != nil {
		if _, err := tx.Exec(ctx,
			"DELETE FROM technician_schedules WHERE technician_id = $1", techID,
		); err != nil {
			return fmt.Errorf("clear schedule: %w", err)
		}
		for _, e := range *input.Schedule {
			var startTime, endTime pgtype.Time
			if !e.IsOff {
				if startTime, err = parseTime(e.StartTime); err != nil {
					return fmt.Errorf("start_time day %d: %w", e.DayOfWeek, err)
				}
				if endTime, err = parseTime(e.EndTime); err != nil {
					return fmt.Errorf("end_time day %d: %w", e.DayOfWeek, err)
				}
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO technician_schedules (technician_id, day_of_week, is_off, start_time, end_time)
				VALUES ($1, $2, $3, $4, $5)
			`, techID, e.DayOfWeek, e.IsOff, startTime, endTime); err != nil {
				return fmt.Errorf("insert schedule day %d: %w", e.DayOfWeek, err)
			}
		}
	}

	return tx.Commit(ctx)
}

func (r *repository) DeleteTechnician(ctx context.Context, techID, shopID uuid.UUID) error {
	result, err := r.pool.Exec(ctx,
		"UPDATE technicians SET is_active = FALSE WHERE id = $1 AND shop_id = $2 AND is_active = TRUE",
		techID, shopID,
	)
	if err != nil {
		return fmt.Errorf("delete technician: %w", err)
	}
	if result.RowsAffected() == 0 {
		return ErrTechnicianNotFound
	}
	return nil
}


func (r *repository) CheckEmailExists(ctx context.Context, email string, excludeUserID uuid.UUID) (bool, error) {
	var exists bool
	if err := r.pool.QueryRow(ctx,
		"SELECT EXISTS(SELECT 1 FROM users WHERE email = $1 AND id != $2)",
		email, excludeUserID,
	).Scan(&exists); err != nil {
		return false, fmt.Errorf("check email: %w", err)
	}
	return exists, nil
}

// -- helpers --

func toNullText(s string) pgtype.Text {
	return pgtype.Text{String: s, Valid: s != ""}
}

func formatTime(t pgtype.Time) string {
	if !t.Valid {
		return ""
	}
	s := t.Microseconds / 1_000_000
	return fmt.Sprintf("%02d:%02d", s/3600, (s%3600)/60)
}

func parseTime(s string) (pgtype.Time, error) {
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return pgtype.Time{}, fmt.Errorf("want HH:MM, got %q", s)
	}
	h, err := strconv.Atoi(parts[0])
	if err != nil || h < 0 || h > 23 {
		return pgtype.Time{}, fmt.Errorf("invalid hour in %q", s)
	}
	m, err := strconv.Atoi(parts[1])
	if err != nil || m < 0 || m > 59 {
		return pgtype.Time{}, fmt.Errorf("invalid minute in %q", s)
	}
	return pgtype.Time{Microseconds: int64(h*3600+m*60) * 1_000_000, Valid: true}, nil
}

func isUniqueViolation(err error, constraint string) bool {
	type pgErr interface {
		SQLState() string
		ConstraintName() string
	}
	var pe pgErr
	if errors.As(err, &pe) {
		if pe.SQLState() != "23505" {
			return false
		}
		return constraint == "" || pe.ConstraintName() == constraint
	}
	return constraint != "" && strings.Contains(err.Error(), constraint)
}
