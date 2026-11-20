package notification

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/gin-gonic/gin"
)

type Handler struct {
	svc        *Service
	cronSecret string
}

func NewHandler(svc *Service, cronSecret string) *Handler {
	return &Handler{svc: svc, cronSecret: cronSecret}
}

func (h *Handler) RegisterUserRoutes(protected *gin.RouterGroup) {
	protected.GET("/notifications", h.list)
	protected.PATCH("/notifications/:notificationId/read", h.markRead)
	protected.POST("/notifications/read-all", h.markAllRead)
}

func (h *Handler) RegisterWorkspaceRoutes(wsGroup *gin.RouterGroup) {
	wsGroup.POST("/notifications/sync-deadlines", h.syncWorkspaceDeadlines)
}

func (h *Handler) RegisterCronRoutes(api *gin.RouterGroup) {
	api.POST("/internal/reminders/process", h.processCron)
}

func (h *Handler) list(c *gin.Context) {
	workspaceID := strings.TrimSpace(c.Query("workspace_id"))
	unreadOnly := strings.EqualFold(c.Query("unread_only"), "true")
	limit := 50
	if raw := c.Query("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	items, unreadCount, err := h.svc.ListForUser(c.Request.Context(), auth.UserID(c), workspaceID, unreadOnly, limit)
	if err != nil {
		httputil.InternalError(c, "failed to list notifications")
		return
	}
	httputil.JSON(c, http.StatusOK, gin.H{
		"items":        items,
		"unread_count": unreadCount,
	})
}

func (h *Handler) markRead(c *gin.Context) {
	n, err := h.svc.MarkRead(c.Request.Context(), auth.UserID(c), c.Param("notificationId"))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			httputil.NotFound(c, "not_found", "notification not found")
			return
		}
		httputil.InternalError(c, "failed to mark notification read")
		return
	}
	httputil.JSON(c, http.StatusOK, n)
}

func (h *Handler) markAllRead(c *gin.Context) {
	var req struct {
		WorkspaceID string `json:"workspace_id"`
	}
	_ = c.ShouldBindJSON(&req)
	updated, err := h.svc.MarkAllRead(c.Request.Context(), auth.UserID(c), strings.TrimSpace(req.WorkspaceID))
	if err != nil {
		httputil.InternalError(c, "failed to mark notifications read")
		return
	}
	httputil.JSON(c, http.StatusOK, gin.H{"updated_count": updated})
}

func (h *Handler) syncWorkspaceDeadlines(c *gin.Context) {
	window := 24 * time.Hour
	if raw := c.Query("window_hours"); raw != "" {
		if hrs, err := strconv.Atoi(raw); err == nil && hrs > 0 && hrs <= 168 {
			window = time.Duration(hrs) * time.Hour
		}
	}
	summary, err := h.svc.ProcessDeadlines(c.Request.Context(), c.Param("workspaceId"), time.Now().UTC(), window)
	if err != nil {
		httputil.InternalError(c, "failed to sync deadline notifications")
		return
	}
	httputil.JSON(c, http.StatusOK, summary)
}

func (h *Handler) processCron(c *gin.Context) {
	if h.cronSecret == "" {
		httputil.Error(c, http.StatusServiceUnavailable, "cron_unconfigured", "CRON_SECRET is not configured", nil)
		return
	}
	provided := strings.TrimSpace(c.GetHeader("X-Cron-Secret"))
	if provided == "" {
		rawAuth := strings.TrimSpace(c.GetHeader("Authorization"))
		if strings.HasPrefix(strings.ToLower(rawAuth), "bearer ") {
			provided = strings.TrimSpace(rawAuth[len("Bearer "):])
		}
	}
	if subtle.ConstantTimeCompare([]byte(provided), []byte(h.cronSecret)) != 1 {
		httputil.Unauthorized(c, "unauthorized", "invalid cron secret")
		return
	}
	summary, err := h.svc.ProcessDeadlines(c.Request.Context(), "", time.Now().UTC(), 24*time.Hour)
	if err != nil {
		httputil.InternalError(c, "failed to process reminders")
		return
	}
	httputil.JSON(c, http.StatusOK, summary)
}
