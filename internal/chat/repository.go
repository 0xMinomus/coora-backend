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
	CreateMessage(ctx context.Context, in CreateInput) (Message, error)
	Update(ctx context.Context, workspaceID, messageID, senderID, content string) (Message, error)
	Delete(ctx context.Context, workspaceID, messageID, senderID string) error

	CreateVoiceNote(ctx context.Context, workspaceID, uploaderID, mimeType string, durationMs int, data []byte) (VoiceNote, error)
	GetVoiceNote(ctx context.Context, workspaceID, voiceNoteID string) (VoiceNoteAudio, error)
}

type messageRow struct {
	ID              string     `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	WorkspaceID     string     `gorm:"column:workspace_id"`
	Channel         string     `gorm:"column:channel"`
	SenderID        string     `gorm:"column:sender_id"`
	MessageType     string     `gorm:"column:message_type"`
	Content         string     `gorm:"column:content"`
	VoiceNoteID     *string    `gorm:"column:voice_note_id"`
	AudioMIME       string     `gorm:"column:audio_mime_type"`
	AudioDurationMs int        `gorm:"column:audio_duration_ms"`
	ReplyToID       *string    `gorm:"column:reply_to_id"`
	CreatedAt       time.Time  `gorm:"column:created_at"`
	EditedAt        *time.Time `gorm:"column:edited_at"`
}

func (messageRow) TableName() string { return "messages" }

type voiceNoteRow struct {
	ID          string    `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	WorkspaceID string    `gorm:"column:workspace_id"`
	UploaderID  string    `gorm:"column:uploader_id"`
	MimeType    string    `gorm:"column:mime_type"`
	DurationMs  int       `gorm:"column:duration_ms"`
	SizeBytes   int       `gorm:"column:size_bytes"`
	AudioData   []byte    `gorm:"column:audio_data"`
	CreatedAt   time.Time `gorm:"column:created_at"`
}

func (voiceNoteRow) TableName() string { return "chat_voice_notes" }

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
		Select("m.id, m.workspace_id, m.channel, m.sender_id, u.display_name AS sender_name, m.message_type, m.content, m.voice_note_id, m.audio_mime_type, m.audio_duration_ms, m.reply_to_id, m.created_at, m.edited_at").
		Joins("JOIN users u ON u.id = m.sender_id").
		Where("m.workspace_id = ? AND m.channel = ?", workspaceID, channel)
	if before != nil {
		q = q.Where("m.created_at < ?", *before)
	}
	out := []Message{}
	if err := q.Order("m.created_at DESC").Limit(limit).Scan(&out).Error; err != nil {
		return nil, err
	}
	for i := range out {
		hydrateMessage(&out[i])
	}
	return out, nil
}

func (r *GormRepository) Create(ctx context.Context, workspaceID, channel, senderID, content string, replyToID *string) (Message, error) {
	return r.CreateMessage(ctx, CreateInput{
		WorkspaceID: workspaceID,
		Channel:     channel,
		SenderID:    senderID,
		MessageType: "text",
		Content:     content,
		ReplyToID:   replyToID,
	})
}

func (r *GormRepository) CreateMessage(ctx context.Context, in CreateInput) (Message, error) {
	channel := strings.TrimSpace(in.Channel)
	if channel == "" {
		channel = "general"
	}
	msgType := strings.TrimSpace(in.MessageType)
	if msgType == "" {
		msgType = "text"
	}
	row := messageRow{
		WorkspaceID: in.WorkspaceID,
		Channel:     channel,
		SenderID:    in.SenderID,
		MessageType: msgType,
		Content:     strings.TrimSpace(in.Content),
		VoiceNoteID: in.VoiceNoteID,
		ReplyToID:   in.ReplyToID,
	}

	if in.ReplyToID != nil && strings.TrimSpace(*in.ReplyToID) != "" {
		replyID := strings.TrimSpace(*in.ReplyToID)
		var replyCount int64
		if err := r.db.WithContext(ctx).
			Table("messages").
			Where("workspace_id = ? AND id = ?", in.WorkspaceID, replyID).
			Count(&replyCount).Error; err != nil {
			return Message{}, err
		}
		if replyCount == 0 {
			return Message{}, ErrReplyTargetNotFound
		}
		row.ReplyToID = &replyID
	} else {
		row.ReplyToID = nil
	}

	if msgType == "voice_note" {
		if in.VoiceNoteID == nil || strings.TrimSpace(*in.VoiceNoteID) == "" {
			return Message{}, ErrVoiceNoteNotFound
		}
		var vn voiceNoteRow
		err := r.db.WithContext(ctx).
			Select("id, mime_type, duration_ms").
			Where("workspace_id = ? AND id = ?", in.WorkspaceID, strings.TrimSpace(*in.VoiceNoteID)).
			First(&vn).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return Message{}, ErrVoiceNoteNotFound
		}
		if err != nil {
			return Message{}, err
		}
		row.VoiceNoteID = &vn.ID
		row.AudioMIME = vn.MimeType
		row.AudioDurationMs = vn.DurationMs
	}

	if err := r.db.WithContext(ctx).Create(&row).Error; err != nil {
		return Message{}, err
	}
	return r.getWithSender(ctx, in.WorkspaceID, row.ID)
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
		Select("id, sender_id, voice_note_id").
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
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("workspace_id = ? AND id = ?", workspaceID, messageID).Delete(&messageRow{}).Error; err != nil {
			return err
		}
		if existing.VoiceNoteID != nil && *existing.VoiceNoteID != "" {
			if err := tx.Exec(`
				DELETE FROM chat_voice_notes
				WHERE workspace_id = ? AND id = ?
				  AND NOT EXISTS (SELECT 1 FROM messages WHERE voice_note_id = ?)
			`, workspaceID, *existing.VoiceNoteID, *existing.VoiceNoteID).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *GormRepository) CreateVoiceNote(ctx context.Context, workspaceID, uploaderID, mimeType string, durationMs int, data []byte) (VoiceNote, error) {
	if durationMs < 0 {
		durationMs = 0
	}
	if durationMs > MaxVoiceNoteDurationMs {
		durationMs = MaxVoiceNoteDurationMs
	}

	// Best-effort cleanup of orphaned voice notes older than 1 hour in this workspace.
	_ = r.db.WithContext(ctx).Exec(
		`DELETE FROM chat_voice_notes
		 WHERE workspace_id = ?
		   AND created_at < NOW() - INTERVAL '1 hour'
		   AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.voice_note_id = chat_voice_notes.id)`,
		workspaceID,
	).Error

	var stats struct {
		Cnt        int64 `gorm:"column:cnt"`
		TotalBytes int64 `gorm:"column:total_bytes"`
	}
	if err := r.db.WithContext(ctx).
		Table("chat_voice_notes").
		Select("COUNT(*) AS cnt, COALESCE(SUM(size_bytes), 0) AS total_bytes").
		Where("workspace_id = ?", workspaceID).
		Scan(&stats).Error; err != nil {
		return VoiceNote{}, err
	}
	if stats.Cnt >= MaxWorkspaceVoiceNoteCount || stats.TotalBytes+int64(len(data)) > MaxWorkspaceVoiceNoteBytes {
		return VoiceNote{}, ErrVoiceNoteQuotaExceeded
	}

	row := voiceNoteRow{
		WorkspaceID: workspaceID,
		UploaderID:  uploaderID,
		MimeType:    mimeType,
		DurationMs:  durationMs,
		SizeBytes:   len(data),
		AudioData:   data,
	}
	if err := r.db.WithContext(ctx).Create(&row).Error; err != nil {
		return VoiceNote{}, err
	}
	return VoiceNote{
		ID:          row.ID,
		WorkspaceID: row.WorkspaceID,
		UploaderID:  row.UploaderID,
		AudioURL:    VoiceNoteDownloadURL(row.WorkspaceID, row.ID),
		MimeType:    row.MimeType,
		DurationMs:  row.DurationMs,
		SizeBytes:   row.SizeBytes,
		CreatedAt:   row.CreatedAt,
	}, nil
}

func (r *GormRepository) GetVoiceNote(ctx context.Context, workspaceID, voiceNoteID string) (VoiceNoteAudio, error) {
	var row voiceNoteRow
	err := r.db.WithContext(ctx).
		Where("workspace_id = ? AND id = ?", workspaceID, voiceNoteID).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return VoiceNoteAudio{}, ErrVoiceNoteNotFound
	}
	if err != nil {
		return VoiceNoteAudio{}, err
	}
	return VoiceNoteAudio{
		ID:          row.ID,
		WorkspaceID: row.WorkspaceID,
		MimeType:    row.MimeType,
		DurationMs:  row.DurationMs,
		SizeBytes:   row.SizeBytes,
		Data:        row.AudioData,
		CreatedAt:   row.CreatedAt,
	}, nil
}

func (r *GormRepository) getWithSender(ctx context.Context, workspaceID, messageID string) (Message, error) {
	var m Message
	err := r.db.WithContext(ctx).
		Table("messages AS m").
		Select("m.id, m.workspace_id, m.channel, m.sender_id, u.display_name AS sender_name, m.message_type, m.content, m.voice_note_id, m.audio_mime_type, m.audio_duration_ms, m.reply_to_id, m.created_at, m.edited_at").
		Joins("JOIN users u ON u.id = m.sender_id").
		Where("m.workspace_id = ? AND m.id = ?", workspaceID, messageID).
		Limit(1).
		Scan(&m).Error
	if err != nil {
		return Message{}, err
	}
	hydrateMessage(&m)
	return m, nil
}

func hydrateMessage(m *Message) {
	if m.MessageType == "" {
		m.MessageType = "text"
	}
	if m.VoiceNoteID != nil && *m.VoiceNoteID != "" {
		m.AudioURL = VoiceNoteDownloadURL(m.WorkspaceID, *m.VoiceNoteID)
	}
}
