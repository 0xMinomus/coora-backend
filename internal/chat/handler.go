package chat

import (
	"bytes"
	"errors"
	"io"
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
}

func NewHandler(repo Repository, broadcaster realtime.Broadcaster) *Handler {
	return &Handler{repo: repo, broadcaster: broadcaster}
}

func (h *Handler) RegisterRoutes(wsGroup *gin.RouterGroup) {
	wsGroup.GET("/messages", h.listMessages)
	wsGroup.POST("/messages", h.createMessage)
	wsGroup.POST("/messages/voice-note", h.createVoiceNoteMessage)
	wsGroup.PATCH("/messages/:messageId", h.updateMessage)
	wsGroup.DELETE("/messages/:messageId", h.deleteMessage)
	wsGroup.POST("/voice-notes", h.uploadVoiceNote)
}

// RegisterAudioRoute mounts the authenticated audio streaming endpoint (supports Bearer header or ?token=).
func (h *Handler) RegisterAudioRoute(audioWSGroup *gin.RouterGroup) {
	audioWSGroup.GET("/voice-notes/:voiceNoteId", h.getVoiceNote)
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

func (h *Handler) createMessage(c *gin.Context) {
	if strings.HasPrefix(strings.ToLower(c.ContentType()), "multipart/form-data") {
		h.createVoiceNoteMessage(c)
		return
	}

	var req struct {
		Channel     string  `json:"channel"`
		MessageType string  `json:"message_type"`
		Content     string  `json:"content"`
		VoiceNoteID *string `json:"voice_note_id"`
		ReplyToID   *string `json:"reply_to_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httputil.BadRequest(c, "validation_error", "invalid JSON payload")
		return
	}

	msgType := strings.ToLower(strings.TrimSpace(req.MessageType))
	if msgType == "" {
		if req.VoiceNoteID != nil && strings.TrimSpace(*req.VoiceNoteID) != "" {
			msgType = "voice_note"
		} else {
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
		if req.VoiceNoteID == nil || strings.TrimSpace(*req.VoiceNoteID) == "" {
			httputil.BadRequest(c, "validation_error", "voice_note_id is required for voice_note messages")
			return
		}
	default:
		httputil.BadRequest(c, "validation_error", "message_type must be text or voice_note")
		return
	}

	if utf8.RuneCountInString(strings.TrimSpace(req.Channel)) > MaxChannelRunes ||
		utf8.RuneCountInString(strings.TrimSpace(req.Content)) > MaxMessageContentRunes {
		httputil.BadRequest(c, "validation_error", "channel or content exceeds maximum length")
		return
	}

	wsID := c.Param("workspaceId")
	userID := auth.UserID(c)
	msg, err := h.repo.CreateMessage(c.Request.Context(), CreateInput{
		WorkspaceID: wsID,
		Channel:     strings.TrimSpace(req.Channel),
		SenderID:    userID,
		MessageType: msgType,
		Content:     req.Content,
		VoiceNoteID: req.VoiceNoteID,
		ReplyToID:   req.ReplyToID,
	})
	if err != nil {
		if errors.Is(err, ErrVoiceNoteNotFound) {
			httputil.NotFound(c, "not_found", "voice note not found in this workspace")
			return
		}
		if errors.Is(err, ErrReplyTargetNotFound) {
			httputil.NotFound(c, "not_found", "reply target message not found in this workspace")
			return
		}
		httputil.InternalError(c, "failed to send message")
		return
	}
	if h.broadcaster != nil {
		h.broadcaster.Broadcast(wsID, "chat.message_created", userID, msg)
	}
	httputil.JSON(c, http.StatusCreated, msg)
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
	if h.broadcaster != nil {
		h.broadcaster.Broadcast(wsID, "chat.message_created", userID, msg)
	}
	httputil.JSON(c, http.StatusCreated, msg)
}

func (h *Handler) getVoiceNote(c *gin.Context) {
	note, err := h.repo.GetVoiceNote(c.Request.Context(), c.Param("workspaceId"), c.Param("voiceNoteId"))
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
	userID := auth.UserID(c)
	msg, err := h.repo.Update(c.Request.Context(), wsID, c.Param("messageId"), userID, req.Content)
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
