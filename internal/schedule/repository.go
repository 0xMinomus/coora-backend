package schedule

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository interface {
	ListSchedules(ctx context.Context, workspaceID string) ([]Schedule, error)
	CreateSchedule(ctx context.Context, workspaceID, createdBy, title, description, location string, startsAt, endsAt time.Time) (Schedule, error)
	UpdateSchedule(ctx context.Context, workspaceID, scheduleID string, title, description, location *string, startsAt, endsAt *time.Time) (Schedule, error)
	DeleteSchedule(ctx context.Context, workspaceID, scheduleID string) error

	ListAvailabilities(ctx context.Context, workspaceID string) ([]Availability, error)
	CreateAvailability(ctx context.Context, workspaceID, userID string, start, end time.Time, status string) (Availability, error)
	DeleteAvailability(ctx context.Context, workspaceID, availID, userID string) error

	ListReminders(ctx context.Context, workspaceID string) ([]Reminder, error)
	CreateReminder(ctx context.Context, workspaceID, targetType, targetID string, remindAt time.Time) (Reminder, error)
	UpdateReminderStatus(ctx context.Context, workspaceID, reminderID, status string) (Reminder, error)
}

type PostgresRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

func (r *PostgresRepository) ListSchedules(ctx context.Context, workspaceID string) ([]Schedule, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, workspace_id, title, description, starts_at, ends_at, location_or_link, created_by, created_at, updated_at
		FROM schedules
		WHERE workspace_id = $1
		ORDER BY starts_at ASC
	`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Schedule{}
	for rows.Next() {
		var s Schedule
		if err := rows.Scan(&s.ID, &s.WorkspaceID, &s.Title, &s.Description, &s.StartsAt, &s.EndsAt, &s.LocationOrLink, &s.CreatedBy, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *PostgresRepository) CreateSchedule(ctx context.Context, workspaceID, createdBy, title, description, location string, startsAt, endsAt time.Time) (Schedule, error) {
	var s Schedule
	err := r.pool.QueryRow(ctx, `
		INSERT INTO schedules (workspace_id, title, description, starts_at, ends_at, location_or_link, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, workspace_id, title, description, starts_at, ends_at, location_or_link, created_by, created_at, updated_at
	`, workspaceID, strings.TrimSpace(title), strings.TrimSpace(description), startsAt.UTC(), endsAt.UTC(), strings.TrimSpace(location), createdBy).Scan(
		&s.ID, &s.WorkspaceID, &s.Title, &s.Description, &s.StartsAt, &s.EndsAt, &s.LocationOrLink, &s.CreatedBy, &s.CreatedAt, &s.UpdatedAt,
	)
	return s, err
}

func (r *PostgresRepository) UpdateSchedule(ctx context.Context, workspaceID, scheduleID string, title, description, location *string, startsAt, endsAt *time.Time) (Schedule, error) {
	var cur Schedule
	err := r.pool.QueryRow(ctx, `
		SELECT id, workspace_id, title, description, starts_at, ends_at, location_or_link, created_by, created_at, updated_at
		FROM schedules WHERE workspace_id = $1 AND id = $2
	`, workspaceID, scheduleID).Scan(
		&cur.ID, &cur.WorkspaceID, &cur.Title, &cur.Description, &cur.StartsAt, &cur.EndsAt, &cur.LocationOrLink, &cur.CreatedBy, &cur.CreatedAt, &cur.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Schedule{}, ErrScheduleNotFound
	}
	if err != nil {
		return Schedule{}, err
	}

	if title != nil {
		cur.Title = strings.TrimSpace(*title)
	}
	if description != nil {
		cur.Description = strings.TrimSpace(*description)
	}
	if location != nil {
		cur.LocationOrLink = strings.TrimSpace(*location)
	}
	if startsAt != nil {
		cur.StartsAt = startsAt.UTC()
	}
	if endsAt != nil {
		cur.EndsAt = endsAt.UTC()
	}
	if !cur.EndsAt.After(cur.StartsAt) {
		return Schedule{}, ErrInvalidTimeRange
	}

	var updated Schedule
	err = r.pool.QueryRow(ctx, `
		UPDATE schedules
		SET title = $3, description = $4, starts_at = $5, ends_at = $6, location_or_link = $7, updated_at = NOW()
		WHERE workspace_id = $1 AND id = $2
		RETURNING id, workspace_id, title, description, starts_at, ends_at, location_or_link, created_by, created_at, updated_at
	`, workspaceID, scheduleID, cur.Title, cur.Description, cur.StartsAt, cur.EndsAt, cur.LocationOrLink).Scan(
		&updated.ID, &updated.WorkspaceID, &updated.Title, &updated.Description, &updated.StartsAt, &updated.EndsAt, &updated.LocationOrLink, &updated.CreatedBy, &updated.CreatedAt, &updated.UpdatedAt,
	)
	return updated, err
}

func (r *PostgresRepository) DeleteSchedule(ctx context.Context, workspaceID, scheduleID string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM schedules WHERE workspace_id = $1 AND id = $2`, workspaceID, scheduleID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrScheduleNotFound
	}
	return nil
}

func (r *PostgresRepository) ListAvailabilities(ctx context.Context, workspaceID string) ([]Availability, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT sa.id, sa.workspace_id, sa.user_id, u.display_name, sa.slot_start, sa.slot_end, sa.status, sa.created_at
		FROM schedule_availabilities sa
		JOIN users u ON u.id = sa.user_id
		WHERE sa.workspace_id = $1
		ORDER BY sa.slot_start ASC
	`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Availability{}
	for rows.Next() {
		var a Availability
		if err := rows.Scan(&a.ID, &a.WorkspaceID, &a.UserID, &a.UserName, &a.SlotStart, &a.SlotEnd, &a.Status, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *PostgresRepository) CreateAvailability(ctx context.Context, workspaceID, userID string, start, end time.Time, status string) (Availability, error) {
	if status == "" {
		status = "available"
	}
	var a Availability
	err := r.pool.QueryRow(ctx, `
		WITH inserted AS (
			INSERT INTO schedule_availabilities (workspace_id, user_id, slot_start, slot_end, status)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING id, workspace_id, user_id, slot_start, slot_end, status, created_at
		)
		SELECT i.id, i.workspace_id, i.user_id, u.display_name, i.slot_start, i.slot_end, i.status, i.created_at
		FROM inserted i
		JOIN users u ON u.id = i.user_id
	`, workspaceID, userID, start.UTC(), end.UTC(), status).Scan(
		&a.ID, &a.WorkspaceID, &a.UserID, &a.UserName, &a.SlotStart, &a.SlotEnd, &a.Status, &a.CreatedAt,
	)
	return a, err
}

func (r *PostgresRepository) DeleteAvailability(ctx context.Context, workspaceID, availID, userID string) error {
	tag, err := r.pool.Exec(ctx, `
		DELETE FROM schedule_availabilities
		WHERE workspace_id = $1 AND id = $2 AND user_id = $3
	`, workspaceID, availID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrAvailabilityNotFound
	}
	return nil
}

func (r *PostgresRepository) ListReminders(ctx context.Context, workspaceID string) ([]Reminder, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, workspace_id, target_type, target_id, remind_at, delivery_status, sent_at, created_at
		FROM reminders
		WHERE workspace_id = $1
		ORDER BY remind_at ASC
	`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Reminder{}
	for rows.Next() {
		var rm Reminder
		if err := rows.Scan(&rm.ID, &rm.WorkspaceID, &rm.TargetType, &rm.TargetID, &rm.RemindAt, &rm.DeliveryStatus, &rm.SentAt, &rm.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, rm)
	}
	return out, rows.Err()
}

func (r *PostgresRepository) CreateReminder(ctx context.Context, workspaceID, targetType, targetID string, remindAt time.Time) (Reminder, error) {
	var rm Reminder
	err := r.pool.QueryRow(ctx, `
		INSERT INTO reminders (workspace_id, target_type, target_id, remind_at)
		VALUES ($1, $2, $3, $4)
		RETURNING id, workspace_id, target_type, target_id, remind_at, delivery_status, sent_at, created_at
	`, workspaceID, targetType, targetID, remindAt.UTC()).Scan(
		&rm.ID, &rm.WorkspaceID, &rm.TargetType, &rm.TargetID, &rm.RemindAt, &rm.DeliveryStatus, &rm.SentAt, &rm.CreatedAt,
	)
	return rm, err
}

func (r *PostgresRepository) UpdateReminderStatus(ctx context.Context, workspaceID, reminderID, status string) (Reminder, error) {
	var rm Reminder
	err := r.pool.QueryRow(ctx, `
		UPDATE reminders
		SET delivery_status = $3,
		    sent_at = CASE WHEN $3 = 'sent' THEN COALESCE(sent_at, NOW()) ELSE sent_at END
		WHERE workspace_id = $1 AND id = $2
		RETURNING id, workspace_id, target_type, target_id, remind_at, delivery_status, sent_at, created_at
	`, workspaceID, reminderID, status).Scan(
		&rm.ID, &rm.WorkspaceID, &rm.TargetType, &rm.TargetID, &rm.RemindAt, &rm.DeliveryStatus, &rm.SentAt, &rm.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Reminder{}, ErrReminderNotFound
	}
	return rm, err
}
