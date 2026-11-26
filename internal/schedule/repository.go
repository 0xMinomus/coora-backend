package schedule

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Repository interface {
	ListSchedules(ctx context.Context, workspaceID string) ([]Schedule, error)
	CreateSchedule(ctx context.Context, workspaceID, createdBy, title, description, location, color string, startsAt, endsAt time.Time) (Schedule, error)
	UpdateSchedule(ctx context.Context, workspaceID, scheduleID string, title, description, location, color *string, startsAt, endsAt *time.Time) (Schedule, error)
	DeleteSchedule(ctx context.Context, workspaceID, scheduleID string) error

	ListAvailabilities(ctx context.Context, workspaceID string) ([]Availability, error)
	CreateAvailability(ctx context.Context, workspaceID, userID string, start, end time.Time, status string) (Availability, error)
	DeleteAvailability(ctx context.Context, workspaceID, availID, userID string) error

	ListReminders(ctx context.Context, workspaceID string) ([]Reminder, error)
	CreateReminder(ctx context.Context, workspaceID, targetType, targetID string, remindAt time.Time) (Reminder, error)
	UpdateReminderStatus(ctx context.Context, workspaceID, reminderID, status string) (Reminder, error)
}

type scheduleRow struct {
	ID             string    `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	WorkspaceID    string    `gorm:"column:workspace_id"`
	Title          string    `gorm:"column:title"`
	Description    string    `gorm:"column:description"`
	StartsAt       time.Time `gorm:"column:starts_at"`
	EndsAt         time.Time `gorm:"column:ends_at"`
	LocationOrLink string    `gorm:"column:location_or_link"`
	Color          string    `gorm:"column:color"`
	CreatedBy      string    `gorm:"column:created_by"`
	CreatedAt      time.Time `gorm:"column:created_at"`
	UpdatedAt      time.Time `gorm:"column:updated_at"`
}

func (scheduleRow) TableName() string { return "schedules" }

func (r scheduleRow) toDomain() Schedule {
	return Schedule{
		ID:             r.ID,
		WorkspaceID:    r.WorkspaceID,
		Title:          r.Title,
		Description:    r.Description,
		StartsAt:       r.StartsAt,
		EndsAt:         r.EndsAt,
		LocationOrLink: r.LocationOrLink,
		Color:          r.Color,
		CreatedBy:      r.CreatedBy,
		CreatedAt:      r.CreatedAt,
		UpdatedAt:      r.UpdatedAt,
	}
}

type availabilityRow struct {
	ID          string    `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	WorkspaceID string    `gorm:"column:workspace_id"`
	UserID      string    `gorm:"column:user_id"`
	SlotStart   time.Time `gorm:"column:slot_start"`
	SlotEnd     time.Time `gorm:"column:slot_end"`
	Status      string    `gorm:"column:status"`
	CreatedAt   time.Time `gorm:"column:created_at"`
}

func (availabilityRow) TableName() string { return "schedule_availabilities" }

type reminderRow struct {
	ID             string     `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	WorkspaceID    string     `gorm:"column:workspace_id"`
	TargetType     string     `gorm:"column:target_type"`
	TargetID       string     `gorm:"column:target_id"`
	RemindAt       time.Time  `gorm:"column:remind_at"`
	DeliveryStatus string     `gorm:"column:delivery_status"`
	SentAt         *time.Time `gorm:"column:sent_at"`
	CreatedAt      time.Time  `gorm:"column:created_at"`
}

func (reminderRow) TableName() string { return "reminders" }

func (r reminderRow) toDomain() Reminder {
	return Reminder{
		ID:             r.ID,
		WorkspaceID:    r.WorkspaceID,
		TargetType:     r.TargetType,
		TargetID:       r.TargetID,
		RemindAt:       r.RemindAt,
		DeliveryStatus: r.DeliveryStatus,
		SentAt:         r.SentAt,
		CreatedAt:      r.CreatedAt,
	}
}

type GormRepository struct {
	db *gorm.DB
}

func NewGormRepository(db *gorm.DB) *GormRepository {
	return &GormRepository{db: db}
}

func (r *GormRepository) ListSchedules(ctx context.Context, workspaceID string) ([]Schedule, error) {
	var rows []scheduleRow
	if err := r.db.WithContext(ctx).Where("workspace_id = ?", workspaceID).Order("starts_at ASC").Limit(500).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Schedule, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.toDomain())
	}
	return out, nil
}

func (r *GormRepository) CreateSchedule(ctx context.Context, workspaceID, createdBy, title, description, location, color string, startsAt, endsAt time.Time) (Schedule, error) {
	row := scheduleRow{
		WorkspaceID:    workspaceID,
		Title:          strings.TrimSpace(title),
		Description:    strings.TrimSpace(description),
		StartsAt:       startsAt.UTC(),
		EndsAt:         endsAt.UTC(),
		LocationOrLink: strings.TrimSpace(location),
		Color:          strings.TrimSpace(color),
		CreatedBy:      createdBy,
	}
	if err := r.db.WithContext(ctx).Create(&row).Error; err != nil {
		return Schedule{}, err
	}
	return row.toDomain(), nil
}

func (r *GormRepository) UpdateSchedule(ctx context.Context, workspaceID, scheduleID string, title, description, location, color *string, startsAt, endsAt *time.Time) (Schedule, error) {
	var row scheduleRow
	err := r.db.WithContext(ctx).Where("workspace_id = ? AND id = ?", workspaceID, scheduleID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Schedule{}, ErrScheduleNotFound
	}
	if err != nil {
		return Schedule{}, err
	}

	if title != nil {
		row.Title = strings.TrimSpace(*title)
	}
	if description != nil {
		row.Description = strings.TrimSpace(*description)
	}
	if location != nil {
		row.LocationOrLink = strings.TrimSpace(*location)
	}
	if color != nil {
		row.Color = strings.TrimSpace(*color)
	}
	if startsAt != nil {
		row.StartsAt = startsAt.UTC()
	}
	if endsAt != nil {
		row.EndsAt = endsAt.UTC()
	}
	if !row.EndsAt.After(row.StartsAt) {
		return Schedule{}, ErrInvalidTimeRange
	}

	var updated scheduleRow
	if err := r.db.WithContext(ctx).Model(&updated).
		Clauses(clause.Returning{}).
		Where("workspace_id = ? AND id = ?", workspaceID, scheduleID).
		Updates(map[string]any{
			"title":            row.Title,
			"description":      row.Description,
			"starts_at":        row.StartsAt,
			"ends_at":          row.EndsAt,
			"location_or_link": row.LocationOrLink,
			"color":            row.Color,
			"updated_at":       gorm.Expr("NOW()"),
		}).Error; err != nil {
		return Schedule{}, err
	}
	return updated.toDomain(), nil
}

func (r *GormRepository) DeleteSchedule(ctx context.Context, workspaceID, scheduleID string) error {
	res := r.db.WithContext(ctx).Where("workspace_id = ? AND id = ?", workspaceID, scheduleID).Delete(&scheduleRow{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrScheduleNotFound
	}
	return nil
}

func (r *GormRepository) ListAvailabilities(ctx context.Context, workspaceID string) ([]Availability, error) {
	out := []Availability{}
	err := r.db.WithContext(ctx).
		Table("schedule_availabilities AS sa").
		Select("sa.id, sa.workspace_id, sa.user_id, u.display_name AS user_name, sa.slot_start, sa.slot_end, sa.status, sa.created_at").
		Joins("JOIN users u ON u.id = sa.user_id").
		Where("sa.workspace_id = ?", workspaceID).
		Order("sa.slot_start ASC").
		Limit(500).
		Scan(&out).Error
	return out, err
}

func (r *GormRepository) CreateAvailability(ctx context.Context, workspaceID, userID string, start, end time.Time, status string) (Availability, error) {
	if status == "" {
		status = "available"
	}
	row := availabilityRow{
		WorkspaceID: workspaceID,
		UserID:      userID,
		SlotStart:   start.UTC(),
		SlotEnd:     end.UTC(),
		Status:      status,
	}
	if err := r.db.WithContext(ctx).Create(&row).Error; err != nil {
		return Availability{}, err
	}
	var out Availability
	err := r.db.WithContext(ctx).
		Table("schedule_availabilities AS sa").
		Select("sa.id, sa.workspace_id, sa.user_id, u.display_name AS user_name, sa.slot_start, sa.slot_end, sa.status, sa.created_at").
		Joins("JOIN users u ON u.id = sa.user_id").
		Where("sa.id = ?", row.ID).
		Limit(1).
		Scan(&out).Error
	return out, err
}

func (r *GormRepository) DeleteAvailability(ctx context.Context, workspaceID, availID, userID string) error {
	res := r.db.WithContext(ctx).
		Where("workspace_id = ? AND id = ? AND user_id = ?", workspaceID, availID, userID).
		Delete(&availabilityRow{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrAvailabilityNotFound
	}
	return nil
}

func (r *GormRepository) ListReminders(ctx context.Context, workspaceID string) ([]Reminder, error) {
	var rows []reminderRow
	if err := r.db.WithContext(ctx).Where("workspace_id = ?", workspaceID).Order("remind_at ASC").Limit(500).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Reminder, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.toDomain())
	}
	return out, nil
}

func (r *GormRepository) CreateReminder(ctx context.Context, workspaceID, targetType, targetID string, remindAt time.Time) (Reminder, error) {
	var targetCount int64
	switch targetType {
	case "task":
		if err := r.db.WithContext(ctx).Table("tasks").
			Where("id = ? AND workspace_id = ?", targetID, workspaceID).
			Count(&targetCount).Error; err != nil {
			return Reminder{}, err
		}
	case "schedule":
		if err := r.db.WithContext(ctx).Table("schedules").
			Where("id = ? AND workspace_id = ?", targetID, workspaceID).
			Count(&targetCount).Error; err != nil {
			return Reminder{}, err
		}
	default:
		return Reminder{}, ErrReminderTargetNotFound
	}
	if targetCount == 0 {
		return Reminder{}, ErrReminderTargetNotFound
	}

	row := reminderRow{
		WorkspaceID:    workspaceID,
		TargetType:     targetType,
		TargetID:       targetID,
		RemindAt:       remindAt.UTC(),
		DeliveryStatus: "pending",
	}
	if err := r.db.WithContext(ctx).Create(&row).Error; err != nil {
		return Reminder{}, err
	}
	return row.toDomain(), nil
}

func (r *GormRepository) UpdateReminderStatus(ctx context.Context, workspaceID, reminderID, status string) (Reminder, error) {
	updates := map[string]any{
		"delivery_status": status,
	}
	if status == "sent" {
		updates["sent_at"] = gorm.Expr("COALESCE(sent_at, NOW())")
	} else {
		updates["sent_at"] = nil
	}
	var row reminderRow
	res := r.db.WithContext(ctx).Model(&row).
		Clauses(clause.Returning{}).
		Where("workspace_id = ? AND id = ?", workspaceID, reminderID).
		Updates(updates)
	if res.Error != nil {
		return Reminder{}, res.Error
	}
	if res.RowsAffected == 0 {
		return Reminder{}, ErrReminderNotFound
	}
	return row.toDomain(), nil
}
