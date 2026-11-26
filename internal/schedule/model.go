package schedule

import (
	"errors"
	"time"
)

var (
	ErrScheduleNotFound       = errors.New("schedule not found")
	ErrAvailabilityNotFound   = errors.New("availability slot not found")
	ErrReminderNotFound       = errors.New("reminder not found")
	ErrReminderTargetNotFound = errors.New("reminder target not found in workspace")
	ErrInvalidTimeRange       = errors.New("ends_at must be after starts_at")
)

type Schedule struct {
	ID             string    `json:"id"`
	WorkspaceID    string    `json:"workspace_id"`
	Title          string    `json:"title"`
	Description    string    `json:"description"`
	StartsAt       time.Time `json:"starts_at"`
	EndsAt         time.Time `json:"ends_at"`
	LocationOrLink string    `json:"location_or_link"`
	Color          string    `json:"color"`
	CreatedBy      string    `json:"created_by"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type Availability struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspace_id"`
	UserID      string    `json:"user_id"`
	UserName    string    `json:"user_name,omitempty"`
	SlotStart   time.Time `json:"slot_start"`
	SlotEnd     time.Time `json:"slot_end"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
}

type Reminder struct {
	ID             string     `json:"id"`
	WorkspaceID    string     `json:"workspace_id"`
	TargetType     string     `json:"target_type"`
	TargetID       string     `json:"target_id"`
	RemindAt       time.Time  `json:"remind_at"`
	DeliveryStatus string     `json:"delivery_status"`
	SentAt         *time.Time `json:"sent_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}
