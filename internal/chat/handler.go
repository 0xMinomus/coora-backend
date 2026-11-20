package chat

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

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
	wsGroup.PATCH("/messages/:messageId", h.updateMessage)
	wsGroup.DELETE("/messages/:messageId", h.deleteMessage)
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
	var req struct {
		Channel   string  `json:"channel"`
		Content   string  `json:"content"`
		ReplyToID *string `json:"reply_to_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Content) == "" {
		httputil.BadRequest(c, "validation_error", "content is required")
		return
	}
	wsID := c.Param("workspaceId")
	userID := auth.UserID(c)
	msg, err := h.repo.Create(c.Request.Context(), wsID, strings.TrimSpace(req.Channel), userID, req.Content, req.ReplyToID)
	if err != nil {
		httputil.InternalError(c, "failed to send message")
		return
	}
	if h.broadcaster != nil {
		h.broadcaster.Broadcast(wsID, "chat.message_created", userID, msg)
	}
	httputil.JSON(c, http.StatusCreated, msg)
}

func (h *Handler) updateMessage(c *gin.Context) {
	var req struct {
		Content string `json:"content"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Content) == "" {
		httputil.BadRequest(c, "validation_error", "content is required")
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
