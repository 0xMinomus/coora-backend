package chat

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/0xMinomus/coora-backend/internal/realtime"
	"github.com/gin-gonic/gin"
)

type Handler struct {
	repo        Repository
	broadcaster realtime.Broadcaster
	onMessage   func(ctx context.Context, msg Message)
}

func NewHandler(repo Repository, broadcaster realtime.Broadcaster) *Handler {
	return &Handler{repo: repo, broadcaster: broadcaster}
}

// SetMessageHook registers an optional side-effect callback after a message is created (e.g., taskbar Web Push).
func (h *Handler) SetMessageHook(fn func(ctx context.Context, msg Message)) {
	h.onMessage = fn
}

func (h *Handler) RegisterRoutes(wsGroup *gin.RouterGroup) {
	wsGroup.GET("/messages", h.listMessages)
	wsGroup.GET("/messages/reads", h.listReads)
	wsGroup.POST("/messages/read", h.markRead)
	wsGroup.POST("/messages", h.createMessage)
	wsGroup.POST("/messages/voice-note", h.createVoiceNoteMessage)
	wsGroup.POST("/messages/attachment", h.createAttachmentMessage)
	wsGroup.PATCH("/messages/:messageId", h.updateMessage)
	wsGroup.DELETE("/messages/:messageId", h.deleteMessage)
	wsGroup.POST("/voice-notes", h.uploadVoiceNote)
	wsGroup.POST("/attachments", h.uploadAttachment)
}

// RegisterAudioRoute mounts authenticated media streaming endpoints (supports Bearer header, ?ticket=, or ?token=).
func (h *Handler) RegisterAudioRoute(audioWSGroup *gin.RouterGroup) {
	audioWSGroup.GET("/voice-notes/:voiceNoteId", h.getVoiceNote)
	audioWSGroup.GET("/attachments/:attachmentId", h.getAttachment)
}

func (h *Handler) listMessages(c *gin.Context) {
	channel := strings.TrimSpace(c.Query("channel"))
	limit := 50
	if raw := c.Query("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	var before *time.Time
	if raw := strings.TrimSpace(c.Query("before")); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			httputil.BadRequest(c, "validation_error", "before must be RFC3339 timestamp")
			return
		}
		before = &t
	}
	list, err := h.repo.List(c.Request.Context(), c.Param("workspaceId"), channel, limit, before)
	if err != nil {
		httputil.InternalError(c, "failed to list messages")
		return
	}
	httputil.JSON(c, http.StatusOK, list)
}

func (h *Handler) listReads(c *gin.Context) {
	receipts, err := h.repo.ListReadReceipts(c.Request.Context(), c.Param("workspaceId"))
	if err != nil {
		httputil.InternalError(c, "failed to list read receipts")
		return
	}
	httputil.JSON(c, http.StatusOK, receipts)
}

func (h *Handler) markRead(c *gin.Context) {
	var req struct {
		MessageID string `json:"message_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httputil.BadRequest(c, "validation_error", "invalid JSON payload")
		return
	}
	if !httputil.RequireUUID(c, req.MessageID, "message_id") {
		return
	}
	wsID := c.Param("workspaceId")
	userID := auth.UserID(c)
	receipt, advanced, err := h.repo.MarkReadUpTo(c.Request.Context(), wsID, userID, req.MessageID)
	if err != nil {
		if errors.Is(err, ErrMessageNotFound) {
			httputil.NotFound(c, "not_found", "message not found in this workspace")
			return
		}
		httputil.InternalError(c, "failed to update read receipt")
		return
	}
	if advanced && h.broadcaster != nil {
		// Keep event name outside the chat.* prefix so legacy clients do not reload all messages.
		h.broadcaster.Broadcast(wsID, "receipt.updated", userID, gin.H{
			"user_id":      receipt.UserID,
			"last_read_at": receipt.LastReadAt,
		})
	}
	httputil.JSON(c, http.StatusOK, receipt)
}

func (h *Handler) createMessage(c *gin.Context) {
	if strings.HasPrefix(strings.ToLower(c.ContentType()), "multipart/form-data") {
		formType := strings.ToLower(strings.TrimSpace(c.PostForm("message_type")))
		if formType == "voice_note" {
			h.createVoiceNoteMessage(c)
			return
		}
		if formType == "image" || formType == "document" || formType == "audio" {
			h.createAttachmentMessage(c)
			return
		}
		if _, err := c.FormFile("audio"); err == nil {
			h.createVoiceNoteMessage(c)
			return
		}
		h.createAttachmentMessage(c)
		return
	}

	var req struct {
		Channel      string  `json:"channel"`
		MessageType  string  `json:"message_type"`
		Content      string  `json:"content"`
		VoiceNoteID  *string `json:"voice_note_id"`
		AttachmentID *string `json:"attachment_id"`
		ReplyToID    *string `json:"reply_to_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			httputil.Error(c, http.StatusRequestEntityTooLarge, "payload_too_large", "JSON message exceeds 64 KiB; upload photos, documents, or audio via multipart/form-data (/attachments or /messages/attachment)", nil)
			return
		}
		httputil.BadRequest(c, "validation_error", "invalid JSON payload")
		return
	}

	msgType := strings.ToLower(strings.TrimSpace(req.MessageType))
	if msgType == "" {
		switch {
		case req.VoiceNoteID != nil && strings.TrimSpace(*req.VoiceNoteID) != "":
			msgType = "voice_note"
		case req.AttachmentID != nil && strings.TrimSpace(*req.AttachmentID) != "":
			msgType = "document"
		default:
			msgType = "text"
		}
	}

	switch msgType {
	case "text":
		if strings.TrimSpace(req.Content) == "" {
			httputil.BadRequest(c, "validation_error", "content is required")
			return
		}
	case "voice_note":
		if req.VoiceNoteID == nil || !httputil.RequireUUID(c, *req.VoiceNoteID, "voice_note_id") {
			return
		}
	case "image", "document", "audio":
		if req.AttachmentID == nil || !httputil.RequireUUID(c, *req.AttachmentID, "attachment_id") {
			return
		}
	default:
		httputil.BadRequest(c, "validation_error", "message_type must be text, voice_note, image, document, or audio")
		return
	}
	if req.ReplyToID != nil && strings.TrimSpace(*req.ReplyToID) != "" {
		if !httputil.RequireUUID(c, *req.ReplyToID, "reply_to_id") {
			return
		}
	}

	if utf8.RuneCountInString(strings.TrimSpace(req.Channel)) > MaxChannelRunes ||
		utf8.RuneCountInString(strings.TrimSpace(req.Content)) > MaxMessageContentRunes {
		httputil.BadRequest(c, "validation_error", "channel or content exceeds maximum length")
		return
	}

	wsID := c.Param("workspaceId")
	userID := auth.UserID(c)
	msg, err := h.repo.CreateMessage(c.Request.Context(), CreateInput{
		WorkspaceID:  wsID,
		Channel:      strings.TrimSpace(req.Channel),
		SenderID:     userID,
		MessageType:  msgType,
		Content:      req.Content,
		VoiceNoteID:  req.VoiceNoteID,
		AttachmentID: req.AttachmentID,
		ReplyToID:    req.ReplyToID,
	})
	if err != nil {
		if errors.Is(err, ErrVoiceNoteNotFound) {
			httputil.NotFound(c, "not_found", "voice note not found in this workspace")
			return
		}
		if errors.Is(err, ErrAttachmentNotFound) {
			httputil.NotFound(c, "not_found", "attachment not found in this workspace")
			return
		}
		if errors.Is(err, ErrReplyTargetNotFound) {
			httputil.NotFound(c, "not_found", "reply target message not found in this workspace")
			return
		}
		httputil.InternalError(c, "failed to send message")
		return
	}
	h.emitMessage(c, wsID, userID, msg)
	httputil.JSON(c, http.StatusCreated, msg)
}

func (h *Handler) emitMessage(c *gin.Context, wsID, userID string, msg Message) {
	if h.broadcaster != nil {
		h.broadcaster.Broadcast(wsID, "chat.message_created", userID, msg)
	}
	if h.onMessage != nil {
		h.onMessage(c.Request.Context(), msg)
	}
}

func (h *Handler) uploadVoiceNote(c *gin.Context) {
	mimeType, durationMs, data, ok := h.readAndValidateAudio(c)
	if !ok {
		return
	}
	note, err := h.repo.CreateVoiceNote(c.Request.Context(), c.Param("workspaceId"), auth.UserID(c), mimeType, durationMs, data)
	if err != nil {
		if errors.Is(err, ErrVoiceNoteQuotaExceeded) {
			httputil.Error(c, http.StatusRequestEntityTooLarge, "quota_exceeded", ErrVoiceNoteQuotaExceeded.Error(), nil)
			return
		}
		httputil.InternalError(c, "failed to store voice note")
		return
	}
	httputil.JSON(c, http.StatusCreated, note)
}

func (h *Handler) createVoiceNoteMessage(c *gin.Context) {
	channel := strings.TrimSpace(c.PostForm("channel"))
	content := strings.TrimSpace(c.PostForm("content"))
	if utf8.RuneCountInString(channel) > MaxChannelRunes || utf8.RuneCountInString(content) > MaxMessageContentRunes {
		httputil.BadRequest(c, "validation_error", "channel or content exceeds maximum length")
		return
	}
	mimeType, durationMs, data, ok := h.readAndValidateAudio(c)
	if !ok {
		return
	}
	wsID := c.Param("workspaceId")
	userID := auth.UserID(c)
	note, err := h.repo.CreateVoiceNote(c.Request.Context(), wsID, userID, mimeType, durationMs, data)
	if err != nil {
		if errors.Is(err, ErrVoiceNoteQuotaExceeded) {
			httputil.Error(c, http.StatusRequestEntityTooLarge, "quota_exceeded", ErrVoiceNoteQuotaExceeded.Error(), nil)
			return
		}
		httputil.InternalError(c, "failed to store voice note")
		return
	}

	var replyTo *string
	if raw := strings.TrimSpace(c.PostForm("reply_to_id")); raw != "" {
		if !httputil.RequireUUID(c, raw, "reply_to_id") {
			return
		}
		replyTo = &raw
	}
	msg, err := h.repo.CreateMessage(c.Request.Context(), CreateInput{
		WorkspaceID: wsID,
		Channel:     channel,
		SenderID:    userID,
		MessageType: "voice_note",
		Content:     content,
		VoiceNoteID: &note.ID,
		ReplyToID:   replyTo,
	})
	if err != nil {
		if errors.Is(err, ErrReplyTargetNotFound) {
			httputil.NotFound(c, "not_found", "reply target message not found in this workspace")
			return
		}
		httputil.InternalError(c, "failed to send voice note message")
		return
	}
	h.emitMessage(c, wsID, userID, msg)
	httputil.JSON(c, http.StatusCreated, msg)
}

func (h *Handler) uploadAttachment(c *gin.Context) {
	kind, mimeType, fileName, data, ok := h.readAndValidateAttachment(c)
	if !ok {
		return
	}
	att, err := h.repo.CreateAttachment(c.Request.Context(), c.Param("workspaceId"), auth.UserID(c), kind, fileName, mimeType, data)
	if err != nil {
		if errors.Is(err, ErrAttachmentQuotaExceeded) {
			httputil.Error(c, http.StatusRequestEntityTooLarge, "quota_exceeded", ErrAttachmentQuotaExceeded.Error(), nil)
			return
		}
		httputil.InternalError(c, "failed to store attachment")
		return
	}
	httputil.JSON(c, http.StatusCreated, att)
}

func (h *Handler) createAttachmentMessage(c *gin.Context) {
	channel := strings.TrimSpace(c.PostForm("channel"))
	content := strings.TrimSpace(c.PostForm("content"))
	if utf8.RuneCountInString(channel) > MaxChannelRunes || utf8.RuneCountInString(content) > MaxMessageContentRunes {
		httputil.BadRequest(c, "validation_error", "channel or content exceeds maximum length")
		return
	}
	var replyTo *string
	if raw := strings.TrimSpace(c.PostForm("reply_to_id")); raw != "" {
		if !httputil.RequireUUID(c, raw, "reply_to_id") {
			return
		}
		replyTo = &raw
	}
	kind, mimeType, fileName, data, ok := h.readAndValidateAttachment(c)
	if !ok {
		return
	}
	wsID := c.Param("workspaceId")
	userID := auth.UserID(c)
	att, err := h.repo.CreateAttachment(c.Request.Context(), wsID, userID, kind, fileName, mimeType, data)
	if err != nil {
		if errors.Is(err, ErrAttachmentQuotaExceeded) {
			httputil.Error(c, http.StatusRequestEntityTooLarge, "quota_exceeded", ErrAttachmentQuotaExceeded.Error(), nil)
			return
		}
		httputil.InternalError(c, "failed to store attachment")
		return
	}
	msg, err := h.repo.CreateMessage(c.Request.Context(), CreateInput{
		WorkspaceID:  wsID,
		Channel:      channel,
		SenderID:     userID,
		MessageType:  att.Kind,
		Content:      content,
		AttachmentID: &att.ID,
		ReplyToID:    replyTo,
	})
	if err != nil {
		if errors.Is(err, ErrReplyTargetNotFound) {
			httputil.NotFound(c, "not_found", "reply target message not found in this workspace")
			return
		}
		httputil.InternalError(c, "failed to send attachment message")
		return
	}
	h.emitMessage(c, wsID, userID, msg)
	httputil.JSON(c, http.StatusCreated, msg)
}

func (h *Handler) getVoiceNote(c *gin.Context) {
	voiceNoteID := c.Param("voiceNoteId")
	if !httputil.RequireUUID(c, voiceNoteID, "voiceNoteId") {
		return
	}
	note, err := h.repo.GetVoiceNote(c.Request.Context(), c.Param("workspaceId"), voiceNoteID)
	if err != nil {
		if errors.Is(err, ErrVoiceNoteNotFound) {
			httputil.NotFound(c, "not_found", "voice note not found")
			return
		}
		httputil.InternalError(c, "failed to load voice note")
		return
	}
	c.Header("Content-Type", note.MimeType)
	c.Header("Content-Disposition", "inline")
	c.Header("Cache-Control", "private, max-age=86400")
	http.ServeContent(c.Writer, c.Request, note.ID, note.CreatedAt, bytes.NewReader(note.Data))
}

func (h *Handler) getAttachment(c *gin.Context) {
	attID := c.Param("attachmentId")
	if !httputil.RequireUUID(c, attID, "attachmentId") {
		return
	}
	att, err := h.repo.GetAttachment(c.Request.Context(), c.Param("workspaceId"), attID)
	if err != nil {
		if errors.Is(err, ErrAttachmentNotFound) {
			httputil.NotFound(c, "not_found", "attachment not found")
			return
		}
		httputil.InternalError(c, "failed to load attachment")
		return
	}
	c.Header("Content-Type", att.MimeType)
	disp := "attachment"
	if att.Kind == "image" || att.Kind == "audio" || att.MimeType == "application/pdf" {
		disp = "inline"
	}
	if att.FileName != "" {
		c.Header("Content-Disposition", fmt.Sprintf("%s; filename=%q", disp, att.FileName))
	} else {
		c.Header("Content-Disposition", disp)
	}
	c.Header("Cache-Control", "private, max-age=86400")
	http.ServeContent(c.Writer, c.Request, att.ID, att.CreatedAt, bytes.NewReader(att.Data))
}

func (h *Handler) readAndValidateAttachment(c *gin.Context) (kind, mimeType, fileName string, data []byte, ok bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, MaxAttachmentBytes+(128<<10))
	var fh *multipart.FileHeader
	var err error
	for _, field := range []string{"file", "attachment", "image", "document", "audio"} {
		fh, err = c.FormFile(field)
		if err == nil {
			break
		}
	}
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			httputil.Error(c, http.StatusRequestEntityTooLarge, "payload_too_large", ErrAttachmentTooLarge.Error(), nil)
			return "", "", "", nil, false
		}
		httputil.BadRequest(c, "validation_error", "multipart file field ('file', 'attachment', 'image', 'document', or 'audio') is required")
		return "", "", "", nil, false
	}
	if fh.Size <= 0 {
		httputil.BadRequest(c, "validation_error", ErrInvalidAttachment.Error())
		return "", "", "", nil, false
	}
	if fh.Size > MaxAttachmentBytes {
		httputil.Error(c, http.StatusRequestEntityTooLarge, "payload_too_large", ErrAttachmentTooLarge.Error(), nil)
		return "", "", "", nil, false
	}

	f, err := fh.Open()
	if err != nil {
		httputil.BadRequest(c, "validation_error", "failed to read uploaded file")
		return "", "", "", nil, false
	}
	defer f.Close()

	data, err = io.ReadAll(io.LimitReader(f, MaxAttachmentBytes+1))
	if err != nil {
		httputil.BadRequest(c, "validation_error", "failed to read uploaded file stream")
		return "", "", "", nil, false
	}
	if len(data) == 0 {
		httputil.BadRequest(c, "validation_error", ErrInvalidAttachment.Error())
		return "", "", "", nil, false
	}
	if len(data) > MaxAttachmentBytes {
		httputil.Error(c, http.StatusRequestEntityTooLarge, "payload_too_large", ErrAttachmentTooLarge.Error(), nil)
		return "", "", "", nil, false
	}

	rawMIME := fh.Header.Get("Content-Type")
	if formMIME := strings.TrimSpace(c.PostForm("mime_type")); formMIME != "" && rawMIME == "" {
		rawMIME = formMIME
	}
	kind, mimeType, cleanName, valid := ValidateAttachment(rawMIME, fh.Filename, data)
	if !valid {
		httputil.BadRequest(c, "validation_error", ErrInvalidAttachment.Error())
		return "", "", "", nil, false
	}
	return kind, mimeType, cleanName, data, true
}

func (h *Handler) readAndValidateAudio(c *gin.Context) (string, int, []byte, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, MaxVoiceNoteBytes+(128<<10))
	fh, err := c.FormFile("audio")
	if err != nil {
		fh, err = c.FormFile("file")
	}
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			httputil.Error(c, http.StatusRequestEntityTooLarge, "payload_too_large", ErrAudioTooLarge.Error(), nil)
			return "", 0, nil, false
		}
		httputil.BadRequest(c, "validation_error", "multipart audio file field ('audio' or 'file') is required")
		return "", 0, nil, false
	}
	if fh.Size <= 0 {
		httputil.BadRequest(c, "validation_error", ErrInvalidAudio.Error())
		return "", 0, nil, false
	}
	if fh.Size > MaxVoiceNoteBytes {
		httputil.Error(c, http.StatusRequestEntityTooLarge, "payload_too_large", ErrAudioTooLarge.Error(), nil)
		return "", 0, nil, false
	}

	f, err := fh.Open()
	if err != nil {
		httputil.BadRequest(c, "validation_error", "failed to read uploaded audio file")
		return "", 0, nil, false
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, MaxVoiceNoteBytes+1))
	if err != nil {
		httputil.BadRequest(c, "validation_error", "failed to read uploaded audio stream")
		return "", 0, nil, false
	}
	if len(data) == 0 {
		httputil.BadRequest(c, "validation_error", ErrInvalidAudio.Error())
		return "", 0, nil, false
	}
	if len(data) > MaxVoiceNoteBytes {
		httputil.Error(c, http.StatusRequestEntityTooLarge, "payload_too_large", ErrAudioTooLarge.Error(), nil)
		return "", 0, nil, false
	}

	rawMIME := fh.Header.Get("Content-Type")
	if formMIME := strings.TrimSpace(c.PostForm("mime_type")); formMIME != "" && rawMIME == "" {
		rawMIME = formMIME
	}
	mimeType, ok := NormalizeAudioMIME(rawMIME, data)
	if !ok {
		httputil.BadRequest(c, "validation_error", ErrInvalidAudio.Error())
		return "", 0, nil, false
	}

	durationMs := 0
	if rawDur := strings.TrimSpace(c.PostForm("duration_ms")); rawDur != "" {
		n, convErr := strconv.Atoi(rawDur)
		if convErr != nil || n < 0 {
			httputil.BadRequest(c, "validation_error", "duration_ms must be a non-negative integer")
			return "", 0, nil, false
		}
		if n > MaxVoiceNoteDurationMs {
			httputil.BadRequest(c, "validation_error", "duration_ms exceeds maximum of 600000 ms")
			return "", 0, nil, false
		}
		durationMs = n
	}
	return mimeType, durationMs, data, true
}

func (h *Handler) updateMessage(c *gin.Context) {
	var req struct {
		Content string `json:"content"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Content) == "" {
		httputil.BadRequest(c, "validation_error", "content is required")
		return
	}
	if utf8.RuneCountInString(strings.TrimSpace(req.Content)) > MaxMessageContentRunes {
		httputil.BadRequest(c, "validation_error", "content exceeds maximum length")
		return
	}
	wsID := c.Param("workspaceId")
	msgID := c.Param("messageId")
	if !httputil.RequireUUID(c, msgID, "messageId") {
		return
	}
	userID := auth.UserID(c)
	msg, err := h.repo.Update(c.Request.Context(), wsID, msgID, userID, req.Content)
	if err != nil {
		switch {
		case errors.Is(err, ErrMessageNotFound):
			httputil.NotFound(c, "not_found", "message not found")
		case errors.Is(err, ErrForbidden):
			httputil.Forbidden(c, "forbidden", "you can only edit your own message")
		default:
			httputil.InternalError(c, "failed to update message")
		}
		return
	}
	if h.broadcaster != nil {
		h.broadcaster.Broadcast(wsID, "chat.message_updated", userID, msg)
	}
	httputil.JSON(c, http.StatusOK, msg)
}

func (h *Handler) deleteMessage(c *gin.Context) {
	wsID := c.Param("workspaceId")
	msgID := c.Param("messageId")
	if !httputil.RequireUUID(c, msgID, "messageId") {
		return
	}
	userID := auth.UserID(c)
	if err := h.repo.Delete(c.Request.Context(), wsID, msgID, userID); err != nil {
		switch {
		case errors.Is(err, ErrMessageNotFound):
			httputil.NotFound(c, "not_found", "message not found")
		case errors.Is(err, ErrForbidden):
			httputil.Forbidden(c, "forbidden", "you can only delete your own message")
		default:
			httputil.InternalError(c, "failed to delete message")
		}
		return
	}
	if h.broadcaster != nil {
		h.broadcaster.Broadcast(wsID, "chat.message_deleted", userID, gin.H{"id": msgID})
	}
	httputil.JSON(c, http.StatusOK, gin.H{"deleted": true})
}
