package checkin

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Repository interface {
	GetTaskSummary(ctx context.Context, workspaceID, taskID string) (TaskSummary, error)
	ListByTask(ctx context.Context, workspaceID, taskID string) ([]Checkin, error)
	ListBlockers(ctx context.Context, workspaceID, statusFilter string) ([]Checkin, error)
	Create(ctx context.Context, in CreateInput) (Checkin, error)
	FollowUp(ctx context.Context, workspaceID, checkinID, coordinatorID, blockerStatus string, coordinatorNote *string) (Checkin, error)
}

type checkinRow struct {
	ID              string     `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	WorkspaceID     string     `gorm:"column:workspace_id"`
	TaskID          string     `gorm:"column:task_id"`
	AuthorID        string     `gorm:"column:author_id"`
	ProgressPercent int        `gorm:"column:progress_percent"`
	Note            string     `gorm:"column:note"`
	HasBlocker      bool       `gorm:"column:has_blocker"`
	BlockerText     string     `gorm:"column:blocker_text"`
	NeedsHelp       bool       `gorm:"column:needs_help"`
	BlockerStatus   string     `gorm:"column:blocker_status"`
	CoordinatorNote string     `gorm:"column:coordinator_note"`
	ResolvedBy      *string    `gorm:"column:resolved_by"`
	ResolvedAt      *time.Time `gorm:"column:resolved_at"`
	CreatedAt       time.Time  `gorm:"column:created_at"`
	UpdatedAt       time.Time  `gorm:"column:updated_at"`
}

func (checkinRow) TableName() string { return "task_checkins" }

type GormRepository struct {
	db *gorm.DB
}

func NewGormRepository(db *gorm.DB) *GormRepository {
	return &GormRepository{db: db}
}

func (r *GormRepository) GetTaskSummary(ctx context.Context, workspaceID, taskID string) (TaskSummary, error) {
	var t TaskSummary
	res := r.db.WithContext(ctx).
		Table("tasks").
		Select("id, title, created_by").
		Where("workspace_id = ? AND id = ?", workspaceID, taskID).
		Limit(1).
		Scan(&t)
	if res.Error != nil {
		return TaskSummary{}, res.Error
	}
	if res.RowsAffected == 0 {
		return TaskSummary{}, ErrTaskNotFound
	}
	return t, nil
}

func (r *GormRepository) ListByTask(ctx context.Context, workspaceID, taskID string) ([]Checkin, error) {
	out := []Checkin{}
	err := r.db.WithContext(ctx).
		Table("task_checkins AS tc").
		Select("tc.*, t.title AS task_title, u.display_name AS author_name").
		Joins("JOIN tasks t ON t.id = tc.task_id").
		Joins("JOIN users u ON u.id = tc.author_id").
		Where("tc.workspace_id = ? AND tc.task_id = ?", workspaceID, taskID).
		Order("tc.created_at DESC").
		Limit(200).
		Scan(&out).Error
	return out, err
}

func (r *GormRepository) ListBlockers(ctx context.Context, workspaceID, statusFilter string) ([]Checkin, error) {
	q := r.db.WithContext(ctx).
		Table("task_checkins AS tc").
		Select("tc.*, t.title AS task_title, u.display_name AS author_name").
		Joins("JOIN tasks t ON t.id = tc.task_id").
		Joins("JOIN users u ON u.id = tc.author_id").
		Where("tc.workspace_id = ? AND (tc.has_blocker = TRUE OR tc.needs_help = TRUE)", workspaceID)
	if statusFilter != "" && statusFilter != "all" {
		q = q.Where("tc.blocker_status = ?", statusFilter)
	}
	out := []Checkin{}
	err := q.Order("tc.created_at DESC").Limit(200).Scan(&out).Error
	return out, err
}

func (r *GormRepository) Create(ctx context.Context, in CreateInput) (Checkin, error) {
	row := checkinRow{
		WorkspaceID:     in.WorkspaceID,
		TaskID:          in.TaskID,
		AuthorID:        in.AuthorID,
		ProgressPercent: in.ProgressPercent,
		Note:            strings.TrimSpace(in.Note),
		HasBlocker:      in.HasBlocker,
		BlockerText:     strings.TrimSpace(in.BlockerText),
		NeedsHelp:       in.NeedsHelp,
		BlockerStatus:   in.BlockerStatus,
	}
	if err := r.db.WithContext(ctx).Create(&row).Error; err != nil {
		return Checkin{}, err
	}
	return r.getOne(ctx, in.WorkspaceID, row.ID)
}

func (r *GormRepository) FollowUp(ctx context.Context, workspaceID, checkinID, coordinatorID, blockerStatus string, coordinatorNote *string) (Checkin, error) {
	updates := map[string]any{
		"updated_at": gorm.Expr("NOW()"),
	}
	if blockerStatus != "" {
		updates["blocker_status"] = blockerStatus
		switch blockerStatus {
		case "resolved":
			updates["resolved_by"] = coordinatorID
			updates["resolved_at"] = gorm.Expr("COALESCE(resolved_at, NOW())")
		case "open", "acknowledged", "none":
			updates["resolved_by"] = nil
			updates["resolved_at"] = nil
		}
	}
	if coordinatorNote != nil {
		updates["coordinator_note"] = strings.TrimSpace(*coordinatorNote)
	}

	var row checkinRow
	res := r.db.WithContext(ctx).Model(&row).
		Clauses(clause.Returning{}).
		Where("workspace_id = ? AND id = ?", workspaceID, checkinID).
		Updates(updates)
	if res.Error != nil {
		return Checkin{}, res.Error
	}
	if res.RowsAffected == 0 {
		return Checkin{}, ErrCheckinNotFound
	}
	return r.getOne(ctx, workspaceID, checkinID)
}

func (r *GormRepository) getOne(ctx context.Context, workspaceID, checkinID string) (Checkin, error) {
	var out Checkin
	res := r.db.WithContext(ctx).
		Table("task_checkins AS tc").
		Select("tc.*, t.title AS task_title, u.display_name AS author_name").
		Joins("JOIN tasks t ON t.id = tc.task_id").
		Joins("JOIN users u ON u.id = tc.author_id").
		Where("tc.workspace_id = ? AND tc.id = ?", workspaceID, checkinID).
		Limit(1).
		Scan(&out)
	if res.Error != nil {
		return Checkin{}, res.Error
	}
	if res.RowsAffected == 0 {
		return Checkin{}, ErrCheckinNotFound
	}
	return out, nil
}
