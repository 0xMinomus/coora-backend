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

	CreateAttachment(ctx context.Context, workspaceID, uploaderID, kind, fileName, mimeType string, data []byte) (Attachment, error)
	GetAttachment(ctx context.Context, workspaceID, attachmentID string) (AttachmentData, error)

	MarkReadUpTo(ctx context.Context, workspaceID, userID, messageID string) (ReadReceipt, bool, error)
	ListReadReceipts(ctx context.Context, workspaceID string) ([]ReadReceipt, error)
}

type messageRow struct {
	ID                  string     `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	WorkspaceID         string     `gorm:"column:workspace_id"`
	Channel             string     `gorm:"column:channel"`
	SenderID            string     `gorm:"column:sender_id"`
	MessageType         string     `gorm:"column:message_type"`
	Content             string     `gorm:"column:content"`
	VoiceNoteID         *string    `gorm:"column:voice_note_id"`
	AudioMIME           string     `gorm:"column:audio_mime_type"`
	AudioDurationMs     int        `gorm:"column:audio_duration_ms"`
	AttachmentID        *string    `gorm:"column:attachment_id"`
	AttachmentName      string     `gorm:"column:attachment_name"`
	AttachmentMIME      string     `gorm:"column:attachment_mime_type"`
	AttachmentSizeBytes int        `gorm:"column:attachment_size_bytes"`
	ReplyToID           *string    `gorm:"column:reply_to_id"`
	CreatedAt           time.Time  `gorm:"column:created_at"`
	EditedAt            *time.Time `gorm:"column:edited_at"`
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

type attachmentRow struct {
	ID          string    `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	WorkspaceID string    `gorm:"column:workspace_id"`
	UploaderID  string    `gorm:"column:uploader_id"`
	Kind        string    `gorm:"column:kind"`
	FileName    string    `gorm:"column:file_name"`
	MimeType    string    `gorm:"column:mime_type"`
	SizeBytes   int       `gorm:"column:size_bytes"`
	Data        []byte    `gorm:"column:data"`
	CreatedAt   time.Time `gorm:"column:created_at"`
}

func (attachmentRow) TableName() string { return "chat_attachments" }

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
		Select("m.id, m.workspace_id, m.channel, m.sender_id, u.display_name AS sender_name, COALESCE(u.username, '') AS sender_username, m.message_type, m.content, m.voice_note_id, m.audio_mime_type, m.audio_duration_ms, m.attachment_id, m.attachment_name, m.attachment_mime_type, m.attachment_size_bytes, m.reply_to_id, m.created_at, m.edited_at").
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
		WorkspaceID:  in.WorkspaceID,
		Channel:      channel,
		SenderID:     in.SenderID,
		MessageType:  msgType,
		Content:      strings.TrimSpace(in.Content),
		VoiceNoteID:  in.VoiceNoteID,
		AttachmentID: in.AttachmentID,
		ReplyToID:    in.ReplyToID,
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
	} else if msgType == "image" || msgType == "document" || msgType == "audio" || (in.AttachmentID != nil && strings.TrimSpace(*in.AttachmentID) != "") {
		if in.AttachmentID == nil || strings.TrimSpace(*in.AttachmentID) == "" {
			return Message{}, ErrAttachmentNotFound
		}
		var att attachmentRow
		err := r.db.WithContext(ctx).
			Select("id, kind, file_name, mime_type, size_bytes").
			Where("workspace_id = ? AND id = ?", in.WorkspaceID, strings.TrimSpace(*in.AttachmentID)).
			First(&att).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return Message{}, ErrAttachmentNotFound
		}
		if err != nil {
			return Message{}, err
		}
		row.MessageType = att.Kind
		row.AttachmentID = &att.ID
		row.AttachmentName = att.FileName
		row.AttachmentMIME = att.MimeType
		row.AttachmentSizeBytes = att.SizeBytes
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
		Select("id, sender_id, voice_note_id, attachment_id").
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
		if existing.AttachmentID != nil && *existing.AttachmentID != "" {
			if err := tx.Exec(`
				DELETE FROM chat_attachments
				WHERE workspace_id = ? AND id = ?
				  AND NOT EXISTS (SELECT 1 FROM messages WHERE attachment_id = ?)
			`, workspaceID, *existing.AttachmentID, *existing.AttachmentID).Error; err != nil {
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

	var row voiceNoteRow
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		_ = tx.Exec(`SELECT pg_advisory_xact_lock(hashtext('voice:' || ?))`, workspaceID).Error
		_ = tx.Exec(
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
		if err := tx.Table("chat_voice_notes").
			Select("COUNT(*) AS cnt, COALESCE(SUM(size_bytes), 0) AS total_bytes").
			Where("workspace_id = ?", workspaceID).
			Scan(&stats).Error; err != nil {
			return err
		}
		if stats.Cnt >= MaxWorkspaceVoiceNoteCount || stats.TotalBytes+int64(len(data)) > MaxWorkspaceVoiceNoteBytes {
			return ErrVoiceNoteQuotaExceeded
		}

		row = voiceNoteRow{
			WorkspaceID: workspaceID,
			UploaderID:  uploaderID,
			MimeType:    mimeType,
			DurationMs:  durationMs,
			SizeBytes:   len(data),
			AudioData:   data,
		}
		return tx.Create(&row).Error
	})
	if err != nil {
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

func (r *GormRepository) CreateAttachment(ctx context.Context, workspaceID, uploaderID, kind, fileName, mimeType string, data []byte) (Attachment, error) {
	var row attachmentRow
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		_ = tx.Exec(`SELECT pg_advisory_xact_lock(hashtext('attach:' || ?))`, workspaceID).Error
		_ = tx.Exec(
			`DELETE FROM chat_attachments
			 WHERE workspace_id = ?
			   AND created_at < NOW() - INTERVAL '1 hour'
			   AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.attachment_id = chat_attachments.id)`,
			workspaceID,
		).Error

		var stats struct {
			Cnt        int64 `gorm:"column:cnt"`
			TotalBytes int64 `gorm:"column:total_bytes"`
		}
		if err := tx.Table("chat_attachments").
			Select("COUNT(*) AS cnt, COALESCE(SUM(size_bytes), 0) AS total_bytes").
			Where("workspace_id = ?", workspaceID).
			Scan(&stats).Error; err != nil {
			return err
		}
		if stats.Cnt >= MaxWorkspaceAttachCount || stats.TotalBytes+int64(len(data)) > MaxWorkspaceAttachBytes {
			return ErrAttachmentQuotaExceeded
		}

		row = attachmentRow{
			WorkspaceID: workspaceID,
			UploaderID:  uploaderID,
			Kind:        kind,
			FileName:    fileName,
			MimeType:    mimeType,
			SizeBytes:   len(data),
			Data:        data,
		}
		return tx.Create(&row).Error
	})
	if err != nil {
		return Attachment{}, err
	}
	return Attachment{
		ID:          row.ID,
		WorkspaceID: row.WorkspaceID,
		UploaderID:  row.UploaderID,
		Kind:        row.Kind,
		FileName:    row.FileName,
		FileURL:     AttachmentDownloadURL(row.WorkspaceID, row.ID),
		MimeType:    row.MimeType,
		SizeBytes:   row.SizeBytes,
		CreatedAt:   row.CreatedAt,
	}, nil
}

func (r *GormRepository) GetAttachment(ctx context.Context, workspaceID, attachmentID string) (AttachmentData, error) {
	var row attachmentRow
	err := r.db.WithContext(ctx).
		Where("workspace_id = ? AND id = ?", workspaceID, attachmentID).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return AttachmentData{}, ErrAttachmentNotFound
	}
	if err != nil {
		return AttachmentData{}, err
	}
	return AttachmentData{
		ID:          row.ID,
		WorkspaceID: row.WorkspaceID,
		Kind:        row.Kind,
		FileName:    row.FileName,
		MimeType:    row.MimeType,
		SizeBytes:   row.SizeBytes,
		Data:        row.Data,
		CreatedAt:   row.CreatedAt,
	}, nil
}

func (r *GormRepository) getWithSender(ctx context.Context, workspaceID, messageID string) (Message, error) {
	var m Message
	err := r.db.WithContext(ctx).
		Table("messages AS m").
		Select("m.id, m.workspace_id, m.channel, m.sender_id, u.display_name AS sender_name, COALESCE(u.username, '') AS sender_username, m.message_type, m.content, m.voice_note_id, m.audio_mime_type, m.audio_duration_ms, m.attachment_id, m.attachment_name, m.attachment_mime_type, m.attachment_size_bytes, m.reply_to_id, m.created_at, m.edited_at").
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

func (r *GormRepository) MarkReadUpTo(ctx context.Context, workspaceID, userID, messageID string) (ReadReceipt, bool, error) {
	var receipt ReadReceipt
	var advanced bool
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var msgCreatedAt time.Time
		msgRes := tx.Raw(
			`SELECT created_at FROM messages WHERE workspace_id = ? AND id = ? LIMIT 1`,
			workspaceID, messageID,
		).Scan(&msgCreatedAt)
		if msgRes.Error != nil {
			return msgRes.Error
		}
		if msgRes.RowsAffected == 0 {
			return ErrMessageNotFound
		}
		targetAt := msgCreatedAt.UTC()

		var insertedAt time.Time
		insRes := tx.Raw(
			`INSERT INTO chat_reads (workspace_id, user_id, last_read_at, updated_at)
			 VALUES (?, ?, ?, NOW())
			 ON CONFLICT (workspace_id, user_id) DO NOTHING
			 RETURNING last_read_at`,
			workspaceID, userID, targetAt,
		).Scan(&insertedAt)
		if insRes.Error != nil {
			return insRes.Error
		}
		if insRes.RowsAffected > 0 {
			receipt = ReadReceipt{UserID: userID, LastReadAt: insertedAt.UTC()}
			advanced = true
			return nil
		}

		var existingAt time.Time
		lockRes := tx.Raw(
			`SELECT last_read_at FROM chat_reads WHERE workspace_id = ? AND user_id = ? FOR UPDATE`,
			workspaceID, userID,
		).Scan(&existingAt)
		if lockRes.Error != nil {
			return lockRes.Error
		}
		if targetAt.After(existingAt.UTC()) {
			if err := tx.Exec(
				`UPDATE chat_reads SET last_read_at = ?, updated_at = NOW() WHERE workspace_id = ? AND user_id = ?`,
				targetAt, workspaceID, userID,
			).Error; err != nil {
				return err
			}
			receipt = ReadReceipt{UserID: userID, LastReadAt: targetAt}
			advanced = true
			return nil
		}

		receipt = ReadReceipt{UserID: userID, LastReadAt: existingAt.UTC()}
		return nil
	})
	return receipt, advanced, err
}

func (r *GormRepository) ListReadReceipts(ctx context.Context, workspaceID string) ([]ReadReceipt, error) {
	var rows []ReadReceipt
	err := r.db.WithContext(ctx).
		Table("chat_reads AS cr").
		Select("cr.user_id, cr.last_read_at").
		Joins("JOIN workspace_members wm ON wm.workspace_id = cr.workspace_id AND wm.user_id = cr.user_id").
		Where("cr.workspace_id = ?", workspaceID).
		Order("cr.last_read_at DESC, cr.user_id ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []ReadReceipt{}
	}
	for i := range rows {
		rows[i].LastReadAt = rows[i].LastReadAt.UTC()
	}
	return rows, nil
}

func hydrateMessage(m *Message) {
	if m.MessageType == "" {
		m.MessageType = "text"
	}
	if m.VoiceNoteID != nil && *m.VoiceNoteID != "" {
		m.AudioURL = VoiceNoteDownloadURL(m.WorkspaceID, *m.VoiceNoteID)
	}
	if m.AttachmentID != nil && *m.AttachmentID != "" {
		m.AttachmentURL = AttachmentDownloadURL(m.WorkspaceID, *m.AttachmentID)
		if m.MessageType == "audio" && m.AudioURL == "" {
			m.AudioURL = m.AttachmentURL
			m.AudioMIME = m.AttachmentMIME
		}
	}
}
