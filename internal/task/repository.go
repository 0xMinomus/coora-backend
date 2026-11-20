package task

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository interface {
	List(ctx context.Context, workspaceID, statusFilter string) ([]Task, error)
	Get(ctx context.Context, workspaceID, taskID string) (Task, error)
	Create(ctx context.Context, in CreateInput) (Task, error)
	Update(ctx context.Context, workspaceID, taskID string, in UpdateInput) (Task, error)
	Delete(ctx context.Context, workspaceID, taskID string) error
	IsWorkspaceMember(ctx context.Context, workspaceID, userID string) (bool, error)
}

type PostgresRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

func (r *PostgresRepository) IsWorkspaceMember(ctx context.Context, workspaceID, userID string) (bool, error) {
	var ok bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM workspace_members WHERE workspace_id = $1 AND user_id = $2)
	`, workspaceID, userID).Scan(&ok)
	return ok, err
}

func (r *PostgresRepository) List(ctx context.Context, workspaceID, statusFilter string) ([]Task, error) {
	query := `
		SELECT id, workspace_id, title, description, status, priority, position, labels, assignee_id, due_at, version, created_by, created_at, updated_at
		FROM tasks
		WHERE workspace_id = $1
	`
	args := []any{workspaceID}
	if statusFilter != "" {
		query += ` AND status = $2`
		args = append(args, statusFilter)
	}
	query += ` ORDER BY status ASC, position ASC, created_at ASC`

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Task{}
	for rows.Next() {
		var t Task
		if err := rows.Scan(
			&t.ID, &t.WorkspaceID, &t.Title, &t.Description, &t.Status, &t.Priority,
			&t.Position, &t.Labels, &t.AssigneeID, &t.DueAt, &t.Version, &t.CreatedBy, &t.CreatedAt, &t.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if t.Labels == nil {
			t.Labels = []string{}
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r *PostgresRepository) Get(ctx context.Context, workspaceID, taskID string) (Task, error) {
	var t Task
	err := r.pool.QueryRow(ctx, `
		SELECT id, workspace_id, title, description, status, priority, position, labels, assignee_id, due_at, version, created_by, created_at, updated_at
		FROM tasks
		WHERE workspace_id = $1 AND id = $2
	`, workspaceID, taskID).Scan(
		&t.ID, &t.WorkspaceID, &t.Title, &t.Description, &t.Status, &t.Priority,
		&t.Position, &t.Labels, &t.AssigneeID, &t.DueAt, &t.Version, &t.CreatedBy, &t.CreatedAt, &t.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Task{}, ErrTaskNotFound
	}
	if t.Labels == nil {
		t.Labels = []string{}
	}
	return t, err
}

func (r *PostgresRepository) Create(ctx context.Context, in CreateInput) (Task, error) {
	if in.Labels == nil {
		in.Labels = []string{}
	}
	var t Task
	err := r.pool.QueryRow(ctx, `
		INSERT INTO tasks (workspace_id, title, description, status, priority, position, labels, assignee_id, due_at, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING id, workspace_id, title, description, status, priority, position, labels, assignee_id, due_at, version, created_by, created_at, updated_at
	`, in.WorkspaceID, strings.TrimSpace(in.Title), strings.TrimSpace(in.Description),
		in.Status, in.Priority, in.Position, in.Labels, in.AssigneeID, in.DueAt, in.CreatedBy,
	).Scan(
		&t.ID, &t.WorkspaceID, &t.Title, &t.Description, &t.Status, &t.Priority,
		&t.Position, &t.Labels, &t.AssigneeID, &t.DueAt, &t.Version, &t.CreatedBy, &t.CreatedAt, &t.UpdatedAt,
	)
	if t.Labels == nil {
		t.Labels = []string{}
	}
	return t, err
}

func (r *PostgresRepository) Update(ctx context.Context, workspaceID, taskID string, in UpdateInput) (Task, error) {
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

	var updated Task
	err = r.pool.QueryRow(ctx, `
		UPDATE tasks
		SET title = $3,
		    description = $4,
		    status = $5,
		    priority = $6,
		    position = $7,
		    labels = $8,
		    assignee_id = $9,
		    due_at = $10,
		    version = version + 1,
		    updated_at = NOW()
		WHERE workspace_id = $1 AND id = $2 AND version = $11
		RETURNING id, workspace_id, title, description, status, priority, position, labels, assignee_id, due_at, version, created_by, created_at, updated_at
	`, workspaceID, taskID, cur.Title, cur.Description, cur.Status, cur.Priority,
		cur.Position, cur.Labels, cur.AssigneeID, cur.DueAt, cur.Version,
	).Scan(
		&updated.ID, &updated.WorkspaceID, &updated.Title, &updated.Description, &updated.Status, &updated.Priority,
		&updated.Position, &updated.Labels, &updated.AssigneeID, &updated.DueAt, &updated.Version, &updated.CreatedBy, &updated.CreatedAt, &updated.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Task{}, ErrVersionConflict
	}
	if updated.Labels == nil {
		updated.Labels = []string{}
	}
	return updated, err
}

func (r *PostgresRepository) Delete(ctx context.Context, workspaceID, taskID string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM tasks WHERE workspace_id = $1 AND id = $2`, workspaceID, taskID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrTaskNotFound
	}
	return nil
}
