package notification

import (
	"errors"
	"time"
)

var (
	ErrNotFound             = errors.New("notification not found")
	ErrPushEndpointConflict = errors.New("push subscription endpoint belongs to another account")
	ErrPushQuotaExceeded    = errors.New("maximum number of push subscriptions reached for this account")
)

const MaxPushSubscriptionsPerUser = 20

const (
	KindDeadlineUpcoming = "deadline_upcoming"
	KindDeadlineOverdue  = "deadline_overdue"
	KindTaskAssigned     = "task_assigned"
	KindBlockerReported  = "blocker_reported"
	KindBlockerResolved  = "blocker_resolved"
	KindReminder         = "reminder"
	KindChatMessage      = "chat_message"
)

type PushSubscriptionInput struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256DH string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

type Notification struct {
	ID          string     `json:"id"`
	WorkspaceID string     `json:"workspace_id"`
	UserID      string     `json:"user_id"`
	TaskID      *string    `json:"task_id,omitempty"`
	ScheduleID  *string    `json:"schedule_id,omitempty"`
	Kind        string     `json:"kind"`
	Title       string     `json:"title"`
	Body        string     `json:"body"`
	DedupKey    string     `json:"dedup_key"`
	IsRead      bool       `json:"is_read"`
	ReadAt      *time.Time `json:"read_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

type CreateInput struct {
	WorkspaceID string
	UserID      string
	TaskID      *string
	ScheduleID  *string
	Kind        string
	Title       string
	Body        string
	DedupKey    string
}

type DueTask struct {
	ID          string
	WorkspaceID string
	Title       string
	Status      string
	AssigneeID  *string
	CreatedBy   string
	DueAt       time.Time
}

type DueReminder struct {
	ID          string
	WorkspaceID string
	TargetType  string
	TargetID    string
	RemindAt    time.Time
	Title       string
	OwnerUserID string
	TaskStatus  string
}

type ProcessSummary struct {
	ProcessedAt          time.Time `json:"processed_at"`
	TasksEvaluated       int       `json:"tasks_evaluated"`
	RemindersEvaluated   int       `json:"reminders_evaluated"`
	NotificationsCreated int       `json:"notifications_created"`
	DuplicatesSkipped    int       `json:"duplicates_skipped"`
}
