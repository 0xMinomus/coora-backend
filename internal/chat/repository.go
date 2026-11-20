package chat

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
)

type Repository interface {
	List(ctx context.Context, workspaceID, channel string, limit int, before *time.Time) ([]Message, error)
	Create(ctx context.Context, workspaceID, channel, senderID, content string, replyToID *string) (Message, error)
	Update(ctx context.Context, workspaceID, messageID, senderID, content string) (Message, error)
	Delete(ctx context.Context, workspaceID, messageID, senderID string) error
}

type messageRow struct {
	ID          string     `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	WorkspaceID string     `gorm:"column:workspace_id"`
	Channel     string     `gorm:"column:channel"`
	SenderID    string     `gorm:"column:sender_id"`
	Content     string     `gorm:"column:content"`
	ReplyToID   *string    `gorm:"column:reply_to_id"`
	CreatedAt   time.Time  `gorm:"column:created_at"`
	EditedAt    *time.Time `gorm:"column:edited_at"`
}

func (messageRow) TableName() string { return "messages" }

type GormRepository struct {
	db *gorm.DB
}

func NewGormRepository(db *gorm.DB) *GormRepository {
	return &GormRepository{db: db}
}

func (r *GormRepository) List(ctx context.Context, workspaceID, channel string, limit int, before *time.Time) ([]Message, error) {
	if channel == "" {
		channel = "general"
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	q := r.db.WithContext(ctx).
		Table("messages AS m").
		Select("m.id, m.workspace_id, m.channel, m.sender_id, u.display_name AS sender_name, m.content, m.reply_to_id, m.created_at, m.edited_at").
		Joins("JOIN users u ON u.id = m.sender_id").
		Where("m.workspace_id = ? AND m.channel = ?", workspaceID, channel)
	if before != nil {
		q = q.Where("m.created_at < ?", *before)
	}
	out := []Message{}
	err := q.Order("m.created_at DESC").Limit(limit).Scan(&out).Error
	return out, err
}

func (r *GormRepository) Create(ctx context.Context, workspaceID, channel, senderID, content string, replyToID *string) (Message, error) {
	if channel == "" {
		channel = "general"
	}
	row := messageRow{
		WorkspaceID: workspaceID,
		Channel:     channel,
		SenderID:    senderID,
		Content:     strings.TrimSpace(content),
		ReplyToID:   replyToID,
	}
	if err := r.db.WithContext(ctx).Create(&row).Error; err != nil {
		return Message{}, err
	}
	return r.getWithSender(ctx, workspaceID, row.ID)
}

func (r *GormRepository) Update(ctx context.Context, workspaceID, messageID, senderID, content string) (Message, error) {
	var existing messageRow
	err := r.db.WithContext(ctx).
		Select("id, sender_id").
		Where("workspace_id = ? AND id = ?", workspaceID, messageID).
		First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Message{}, ErrMessageNotFound
	}
	if err != nil {
		return Message{}, err
	}
	if existing.SenderID != senderID {
		return Message{}, ErrForbidden
	}

	if err := r.db.WithContext(ctx).
		Model(&messageRow{}).
		Where("workspace_id = ? AND id = ?", workspaceID, messageID).
		Updates(map[string]any{
			"content":   strings.TrimSpace(content),
			"edited_at": gorm.Expr("NOW()"),
		}).Error; err != nil {
		return Message{}, err
	}
	return r.getWithSender(ctx, workspaceID, messageID)
}

func (r *GormRepository) Delete(ctx context.Context, workspaceID, messageID, senderID string) error {
	var existing messageRow
	err := r.db.WithContext(ctx).
		Select("id, sender_id").
		Where("workspace_id = ? AND id = ?", workspaceID, messageID).
		First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrMessageNotFound
	}
	if err != nil {
		return err
	}
	if existing.SenderID != senderID {
		return ErrForbidden
	}
	return r.db.WithContext(ctx).
		Where("workspace_id = ? AND id = ?", workspaceID, messageID).
		Delete(&messageRow{}).Error
}

func (r *GormRepository) getWithSender(ctx context.Context, workspaceID, messageID string) (Message, error) {
	var m Message
	err := r.db.WithContext(ctx).
		Table("messages AS m").
		Select("m.id, m.workspace_id, m.channel, m.sender_id, u.display_name AS sender_name, m.content, m.reply_to_id, m.created_at, m.edited_at").
		Joins("JOIN users u ON u.id = m.sender_id").
		Where("m.workspace_id = ? AND m.id = ?", workspaceID, messageID).
		Limit(1).
		Scan(&m).Error
	return m, err
}
