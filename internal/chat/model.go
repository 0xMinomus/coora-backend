package chat

import (
	"errors"
	"time"
)

var (
	ErrMessageNotFound = errors.New("message not found")
	ErrForbidden       = errors.New("forbidden")
)

type Message struct {
	ID          string     `json:"id"`
	WorkspaceID string     `json:"workspace_id"`
	Channel     string     `json:"channel"`
	SenderID    string     `json:"sender_id"`
	SenderName  string     `json:"sender_name,omitempty"`
	Content     string     `json:"content"`
	ReplyToID   *string    `json:"reply_to_id,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	EditedAt    *time.Time `json:"edited_at,omitempty"`
}
