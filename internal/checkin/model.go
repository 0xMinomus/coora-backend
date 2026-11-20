package checkin

import (
	"errors"
	"time"
)

var (
	ErrCheckinNotFound     = errors.New("task check-in not found")
	ErrTaskNotFound        = errors.New("task not found in workspace")
	ErrInvalidProgress     = errors.New("progress_percent must be between 0 and 100")
	ErrInvalidBlockerState = errors.New("blocker_status must be none, open, acknowledged, or resolved")
)

type Checkin struct {
	ID              string     `json:"id"`
	WorkspaceID     string     `json:"workspace_id"`
	TaskID          string     `json:"task_id"`
	TaskTitle       string     `json:"task_title,omitempty"`
	AuthorID        string     `json:"author_id"`
	AuthorName      string     `json:"author_name,omitempty"`
	ProgressPercent int        `json:"progress_percent"`
	Note            string     `json:"note"`
	HasBlocker      bool       `json:"has_blocker"`
	BlockerText     string     `json:"blocker_text"`
	NeedsHelp       bool       `json:"needs_help"`
	BlockerStatus   string     `json:"blocker_status"`
	CoordinatorNote string     `json:"coordinator_note"`
	ResolvedBy      *string    `json:"resolved_by,omitempty"`
	ResolvedAt      *time.Time `json:"resolved_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type TaskSummary struct {
	ID        string
	Title     string
	CreatedBy string
}

type CreateInput struct {
	WorkspaceID     string
	TaskID          string
	AuthorID        string
	ProgressPercent int
	Note            string
	HasBlocker      bool
	BlockerText     string
	NeedsHelp       bool
	BlockerStatus   string
}
