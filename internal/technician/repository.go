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
	UpdateTechnicianEmail(ctx context.Context, userID uuid.UUID, email string) error
	DeleteTechnician(ctx context.Context, techID, shopID uuid.UUID) error
	CheckEmailExists(ctx context.Context, email string, excludeUserID uuid.UUID) (bool, error)
	CreateNotification(ctx context.Context, userID uuid.UUID, role, notifType, title, body string, metadata []byte) error
}

type repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return &repository{pool: pool}
}

func (r *repository) GetShopState(ctx context.Context, ownerID uuid.UUID) (uuid.UUID, string, bool, error) {
	row, err := sqlc.New(r.pool).GetOwnerShopState(ctx, ownerID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, "", false, nil
		}
		return uuid.Nil, "", false, fmt.Errorf("get shop state: %w", err)
	}
	return row.ID, row.Status, true, nil
}

func (r *repository) CreateTechnician(ctx context.Context, input CreateTechnicianInput) (*TechnicianInfo, error) {
	usernameExists, err := sqlc.New(r.pool).CheckUsernameExists(ctx, input.Username)
	if err != nil {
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
		Email:             pgtype.Text{String: input.Email, Valid: input.Email != ""},
		PhoneNumber:       toNullText(input.PhoneNumber),
		ProfileImageUrl:   toNullText(input.ProfileImageURL),
		IsEmailVerified:   false,
		IsProfileComplete: false,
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

	tech, err := q.CreateTechnicianRecord(ctx, sqlc.CreateTechnicianRecordParams{
		ShopID: input.ShopID,
		UserID: user.ID,
	})
	if err != nil {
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
		if err := q.CreateTechnicianSchedule(ctx, sqlc.CreateTechnicianScheduleParams{
			TechnicianID: tech.ID,
			DayOfWeek:    e.DayOfWeek,
			IsOff:        e.IsOff,
			StartTime:    startTime,
			EndTime:      endTime,
		}); err != nil {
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
		ID:        tech.ID,
		UserID:    user.ID,
		FullName:  user.FullName,
		Username:  user.Username,
		Email:     user.Email.String,
		IsActive:  true,
		Schedule:  schedule,
		CreatedAt: tech.CreatedAt,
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
	q := sqlc.New(r.pool)

	row, err := q.GetTechnicianByID(ctx, sqlc.GetTechnicianByIDParams{ID: techID, ShopID: shopID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrTechnicianNotFound
		}
		return nil, fmt.Errorf("get technician: %w", err)
	}
	info := technicianRowToInfo(row.ID, row.UserID, row.FullName, row.Username, row.Email, row.IsEmailVerified, row.PhoneNumber, row.ProfileImageUrl, row.IsActive, row.CreatedAt)

	scheduleRows, err := q.ListTechnicianSchedule(ctx, techID)
	if err != nil {
		return nil, fmt.Errorf("query schedule: %w", err)
	}
	info.Schedule = make([]ScheduleEntry, len(scheduleRows))
	for i, s := range scheduleRows {
		info.Schedule[i] = scheduleRowToEntry(s.ID, s.DayOfWeek, s.IsOff, s.StartTime, s.EndTime)
	}

	return &info, nil
}

func (r *repository) ListTechnicians(ctx context.Context, shopID uuid.UUID) ([]TechnicianInfo, error) {
	q := sqlc.New(r.pool)

	rows, err := q.ListShopTechnicians(ctx, shopID)
	if err != nil {
		return nil, fmt.Errorf("list technicians: %w", err)
	}

	items := make([]TechnicianInfo, len(rows))
	idxByID := make(map[uuid.UUID]int, len(rows))
	for i, row := range rows {
		items[i] = technicianRowToInfo(row.ID, row.UserID, row.FullName, row.Username, row.Email, row.IsEmailVerified, row.PhoneNumber, row.ProfileImageUrl, row.IsActive, row.CreatedAt)
		items[i].IsBusy = row.IsBusy
		items[i].Schedule = []ScheduleEntry{}
		idxByID[row.ID] = i
	}
	if len(items) == 0 {
		return items, nil
	}

	scheduleRows, err := q.ListShopTechnicianSchedules(ctx, shopID)
	if err != nil {
		return nil, fmt.Errorf("list schedules: %w", err)
	}
	for _, s := range scheduleRows {
		if idx, ok := idxByID[s.TechnicianID]; ok {
			items[idx].Schedule = append(items[idx].Schedule, scheduleRowToEntry(s.ID, s.DayOfWeek, s.IsOff, s.StartTime, s.EndTime))
		}
	}

	taskRows, err := q.ListShopTechnicianActiveTasks(ctx, shopID)
	if err != nil {
		return nil, fmt.Errorf("list active tasks: %w", err)
	}
	for _, t := range taskRows {
		if idx, ok := idxByID[t.TechnicianID]; ok {
			items[idx].AssignedTasks = append(items[idx].AssignedTasks, TaskWindow{
				BookingID:              t.BookingID,
				Status:                 string(t.Status),
				ScheduledTime:          t.ScheduledTime,
				TotalEstimatedDuration: int(t.TotalEstimatedDuration),
			})
		}
	}

	return items, nil
}

func (r *repository) UpdateTechnician(ctx context.Context, techID, shopID uuid.UUID, input PatchTechnicianInput) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	q := sqlc.New(tx)

	userID, err := q.GetActiveTechnicianUserID(ctx, sqlc.GetActiveTechnicianUserIDParams{ID: techID, ShopID: shopID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTechnicianNotFound
		}
		return fmt.Errorf("get technician: %w", err)
	}

	if err := q.PatchTechnicianUser(ctx, sqlc.PatchTechnicianUserParams{
		FullName:        nullableText(input.FullName),
		Username:        nullableText(input.Username),
		PhoneNumber:     nullableText(input.PhoneNumber),
		ProfileImageUrl: nullableText(input.ProfileImageURL),
		Email:           nullableText(input.Email),
		ID:              userID,
	}); err != nil {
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
		if err := q.UpdatePasswordHash(ctx, sqlc.UpdatePasswordHashParams{
			PasswordHash: pgtype.Text{String: string(hash), Valid: true},
			UserID:       userID,
		}); err != nil {
			return fmt.Errorf("update password: %w", err)
		}
	}

	if input.Schedule != nil {
		if err := q.ClearTechnicianSchedule(ctx, techID); err != nil {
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
			if err := q.CreateTechnicianSchedule(ctx, sqlc.CreateTechnicianScheduleParams{
				TechnicianID: techID,
				DayOfWeek:    e.DayOfWeek,
				IsOff:        e.IsOff,
				StartTime:    startTime,
				EndTime:      endTime,
			}); err != nil {
				return fmt.Errorf("insert schedule day %d: %w", e.DayOfWeek, err)
			}
		}
	}

	return tx.Commit(ctx)
}

// UpdateTechnicianEmail sets a technician's email, or clears it back to SQL
// NULL when email is "" (not an empty-string value) — mirrors the profile
// package's own UpdateEmail: users.email has a UNIQUE constraint, and
// Postgres only allows that for NULL, not for repeated empty strings, which
// would break the second technician to have their email removed. Also
// resets is_email_verified back to false, same as any other email change.
func (r *repository) UpdateTechnicianEmail(ctx context.Context, userID uuid.UUID, email string) error {
	var emailParam pgtype.Text
	if email != "" {
		emailParam = pgtype.Text{String: email, Valid: true}
	}
	if _, err := sqlc.New(r.pool).UpdateUserEmail(ctx, sqlc.UpdateUserEmailParams{
		ID:    userID,
		Email: emailParam,
	}); err != nil {
		return fmt.Errorf("update technician email: %w", err)
	}
	return nil
}

// CreateNotification persists a notification row for in-app/notifications-page
// history, mirroring the identical helper in the booking package.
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

func (r *repository) DeleteTechnician(ctx context.Context, techID, shopID uuid.UUID) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	q := sqlc.New(tx)

	userID, err := q.DeactivateTechnician(ctx, sqlc.DeactivateTechnicianParams{ID: techID, ShopID: shopID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTechnicianNotFound
		}
		return fmt.Errorf("delete technician: %w", err)
	}

	// users.username is globally UNIQUE and this row is never hard-deleted,
	// so free the original username for reuse by a future hire — the
	// account is already unusable (is_active = FALSE blocks login).
	if err := q.MangleUsernameForDeactivation(ctx, userID); err != nil {
		return fmt.Errorf("free technician username: %w", err)
	}

	return tx.Commit(ctx)
}

func (r *repository) CheckEmailExists(ctx context.Context, email string, excludeUserID uuid.UUID) (bool, error) {
	exists, err := sqlc.New(r.pool).CheckEmailExistsExcluding(ctx, sqlc.CheckEmailExistsExcludingParams{
		Email:         pgtype.Text{String: email, Valid: true},
		ExcludeUserID: excludeUserID,
	})
	if err != nil {
		return false, fmt.Errorf("check email: %w", err)
	}
	return exists, nil
}

// -- helpers --

func technicianRowToInfo(id, userID uuid.UUID, fullName, username, email string, isEmailVerified bool, phoneNumber, profileImageURL pgtype.Text, isActive bool, createdAt time.Time) TechnicianInfo {
	info := TechnicianInfo{
		ID:              id,
		UserID:          userID,
		FullName:        fullName,
		Username:        username,
		Email:           email,
		IsEmailVerified: isEmailVerified,
		IsActive:        isActive,
		CreatedAt:       createdAt,
	}
	if phoneNumber.Valid {
		info.PhoneNumber = phoneNumber.String
	}
	if profileImageURL.Valid {
		info.ProfileImageURL = profileImageURL.String
	}
	return info
}

func scheduleRowToEntry(id uuid.UUID, dayOfWeek int16, isOff bool, startTime, endTime pgtype.Time) ScheduleEntry {
	e := ScheduleEntry{ID: id, DayOfWeek: dayOfWeek, IsOff: isOff}
	if !isOff {
		e.StartTime = formatTime(startTime)
		e.EndTime = formatTime(endTime)
	}
	return e
}

func toNullText(s string) pgtype.Text {
	return pgtype.Text{String: s, Valid: s != ""}
}

// nullableText converts a *string PATCH field into a pgtype.Text where a nil
// pointer means "leave the column unchanged" (NULL, picked up by COALESCE).
func nullableText(s *string) pgtype.Text {
	if s == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *s, Valid: true}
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
