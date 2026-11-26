package task

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

type Repository interface {
	List(ctx context.Context, workspaceID, statusFilter, assigneeFilter string) ([]Task, error)
	Get(ctx context.Context, workspaceID, taskID string) (Task, error)
	Create(ctx context.Context, in CreateInput) (Task, error)
	Update(ctx context.Context, workspaceID, taskID string, in UpdateInput) (Task, error)
	Delete(ctx context.Context, workspaceID, taskID string) error
	IsWorkspaceMember(ctx context.Context, workspaceID, userID string) (bool, error)
}

// pgTextArray maps PostgreSQL TEXT[] without extra external array driver dependencies.
type pgTextArray []string

func (a pgTextArray) Value() (driver.Value, error) {
	if len(a) == 0 {
		return "{}", nil
	}
	quoted := make([]string, len(a))
	for i, s := range a {
		escaped := strings.ReplaceAll(s, `\`, `\\`)
		escaped = strings.ReplaceAll(escaped, `"`, `\"`)
		quoted[i] = `"` + escaped + `"`
	}
	return "{" + strings.Join(quoted, ",") + "}", nil
}

func (a *pgTextArray) Scan(src any) error {
	if src == nil {
		*a = []string{}
		return nil
	}
	switch v := src.(type) {
	case []string:
		*a = append([]string(nil), v...)
		return nil
	case []byte:
		*a = parsePGArray(string(v))
		return nil
	case string:
		*a = parsePGArray(v)
		return nil
	default:
		return fmt.Errorf("unsupported type for pgTextArray: %T", src)
	}
}

func parsePGArray(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return []string{}
	}
	if strings.HasPrefix(raw, "{") && strings.HasSuffix(raw, "}") {
		raw = raw[1 : len(raw)-1]
	}
	if raw == "" {
		return []string{}
	}
	var out []string
	var cur strings.Builder
	inQuote := false
	escaped := false
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == '"' {
			inQuote = !inQuote
			continue
		}
		if ch == ',' && !inQuote {
			out = append(out, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	out = append(out, cur.String())
	return out
}

type taskRow struct {
	ID          string      `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	WorkspaceID string      `gorm:"column:workspace_id"`
	Title       string      `gorm:"column:title"`
	Description string      `gorm:"column:description"`
	Status      string      `gorm:"column:status"`
	Priority    string      `gorm:"column:priority"`
	Position    int         `gorm:"column:position"`
	Labels      pgTextArray `gorm:"column:labels;type:text[]"`
	AssigneeID  *string     `gorm:"column:assignee_id"`
	DueAt       *time.Time  `gorm:"column:due_at"`
	Version     int         `gorm:"column:version"`
	CreatedBy   string      `gorm:"column:created_by"`
	CreatedAt   time.Time   `gorm:"column:created_at"`
	UpdatedAt   time.Time   `gorm:"column:updated_at"`
}

func (taskRow) TableName() string { return "tasks" }

func (r taskRow) toDomain() Task {
	labels := []string(r.Labels)
	if labels == nil {
		labels = []string{}
	}
	return Task{
		ID:          r.ID,
		WorkspaceID: r.WorkspaceID,
		Title:       r.Title,
		Description: r.Description,
		Status:      r.Status,
		Priority:    r.Priority,
		Position:    r.Position,
		Labels:      labels,
		AssigneeID:  r.AssigneeID,
		DueAt:       r.DueAt,
		Version:     r.Version,
		CreatedBy:   r.CreatedBy,
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
	}
}

type GormRepository struct {
	db *gorm.DB
}

func NewGormRepository(db *gorm.DB) *GormRepository {
	return &GormRepository{db: db}
}

func (r *GormRepository) IsWorkspaceMember(ctx context.Context, workspaceID, userID string) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Table("workspace_members").
		Where("workspace_id = ? AND user_id = ?", workspaceID, userID).
		Count(&count).Error
	return count > 0, err
}

func (r *GormRepository) List(ctx context.Context, workspaceID, statusFilter, assigneeFilter string) ([]Task, error) {
	q := r.db.WithContext(ctx).Where("workspace_id = ?", workspaceID)
	if statusFilter != "" {
		q = q.Where("status = ?", statusFilter)
	}
	if assigneeFilter != "" {
		q = q.Where("assignee_id = ?", assigneeFilter)
	}
	var rows []taskRow
	if err := q.Order("status ASC, position ASC, created_at ASC").Limit(500).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Task, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.toDomain())
	}
	return out, nil
}

func (r *GormRepository) Get(ctx context.Context, workspaceID, taskID string) (Task, error) {
	var row taskRow
	err := r.db.WithContext(ctx).
		Where("workspace_id = ? AND id = ?", workspaceID, taskID).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Task{}, ErrTaskNotFound
	}
	if err != nil {
		return Task{}, err
	}
	return row.toDomain(), nil
}

func (r *GormRepository) Create(ctx context.Context, in CreateInput) (Task, error) {
	labels := in.Labels
	if labels == nil {
		labels = []string{}
	}
	row := taskRow{
		WorkspaceID: in.WorkspaceID,
		Title:       strings.TrimSpace(in.Title),
		Description: strings.TrimSpace(in.Description),
		Status:      in.Status,
		Priority:    in.Priority,
		Position:    in.Position,
		Labels:      pgTextArray(labels),
		AssigneeID:  in.AssigneeID,
		DueAt:       in.DueAt,
		Version:     1,
		CreatedBy:   in.CreatedBy,
	}
	if err := r.db.WithContext(ctx).Create(&row).Error; err != nil {
		return Task{}, err
	}
	return row.toDomain(), nil
}

func (r *GormRepository) Update(ctx context.Context, workspaceID, taskID string, in UpdateInput) (Task, error) {
	cur, err := r.Get(ctx, workspaceID, taskID)
	if err != nil {
		return Task{}, err
	}
	if in.Version != nil && *in.Version != cur.Version {
		return Task{}, ErrVersionConflict
	}

	if in.Title != nil {
		cur.Title = strings.TrimSpace(*in.Title)
	}
	if in.Description != nil {
		cur.Description = strings.TrimSpace(*in.Description)
	}
	if in.Status != nil {
		cur.Status = *in.Status
	}
	if in.Priority != nil {
		cur.Priority = *in.Priority
	}
	if in.Position != nil {
		cur.Position = *in.Position
	}
	if in.Labels != nil {
		cur.Labels = in.Labels
	}
	if in.ClearAssign {
		cur.AssigneeID = nil
	} else if in.AssigneeID != nil {
		cur.AssigneeID = in.AssigneeID
	}
	if in.ClearDueAt {
		cur.DueAt = nil
	} else if in.DueAt != nil {
		cur.DueAt = in.DueAt
	}

	res := r.db.WithContext(ctx).Model(&taskRow{}).
		Where("workspace_id = ? AND id = ? AND version = ?", workspaceID, taskID, cur.Version).
		Updates(map[string]any{
			"title":       cur.Title,
			"description": cur.Description,
			"status":      cur.Status,
			"priority":    cur.Priority,
			"position":    cur.Position,
			"labels":      pgTextArray(cur.Labels),
			"assignee_id": cur.AssigneeID,
			"due_at":      cur.DueAt,
			"version":     gorm.Expr("version + 1"),
			"updated_at":  gorm.Expr("NOW()"),
		})
	if res.Error != nil {
		return Task{}, res.Error
	}
	if res.RowsAffected == 0 {
		return Task{}, ErrVersionConflict
	}
	return r.Get(ctx, workspaceID, taskID)
}

func (r *GormRepository) Delete(ctx context.Context, workspaceID, taskID string) error {
	res := r.db.WithContext(ctx).
		Where("workspace_id = ? AND id = ?", workspaceID, taskID).
		Delete(&taskRow{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrTaskNotFound
	}
	return nil
}
