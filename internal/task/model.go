package task

import (
	"errors"
	"time"
)

var (
	ErrTaskNotFound       = errors.New("task not found")
	ErrVersionConflict    = errors.New("task version conflict; refresh and retry")
	ErrInvalidStatus      = errors.New("status must be not_started, in_progress, or completed")
	ErrInvalidPriority    = errors.New("priority must be low, medium, or high")
	ErrAssigneeNotInSpace = errors.New("assignee must be a member of this workspace")
)

const (
	StatusNotStarted = "not_started"
	StatusInProgress = "in_progress"
	StatusCompleted  = "completed"
)

type Task struct {
	ID          string     `json:"id"`
	WorkspaceID string     `json:"workspace_id"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Status      string     `json:"status"`
	Priority    string     `json:"priority"`
	Position    int        `json:"position"`
	Labels      []string   `json:"labels"`
	AssigneeID  *string    `json:"assignee_id,omitempty"`
	DueAt       *time.Time `json:"due_at,omitempty"`
	Version     int        `json:"version"`
	CreatedBy   string     `json:"created_by"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

type CreateInput struct {
	WorkspaceID string
	Title       string
	Description string
	Status      string
	Priority    string
	Position    int
	Labels      []string
	AssigneeID  *string
	DueAt       *time.Time
	CreatedBy   string
}

type UpdateInput struct {
	Title       *string
	Description *string
	Status      *string
	Priority    *string
	Position    *int
	Labels      []string // nil means keep existing
	AssigneeID  *string
	ClearAssign bool
	DueAt       *time.Time
	ClearDueAt  bool
	Version     *int // optional optimistic concurrency check
}

func IsValidStatus(s string) bool {
	return s == StatusNotStarted || s == StatusInProgress || s == StatusCompleted
}

func IsValidPriority(p string) bool {
	return p == "low" || p == "medium" || p == "high"
}
