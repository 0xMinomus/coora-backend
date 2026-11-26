package notification

import (
	"crypto/subtle"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/0xMinomus/coora-backend/internal/webpush"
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

	protected.GET("/notifications/push/vapid-public-key", h.vapidPublicKey)
	protected.POST("/notifications/push/subscribe", h.subscribePush)
	protected.DELETE("/notifications/push/subscribe", h.unsubscribePush)
	protected.POST("/notifications/push/test", h.testPush)
}

func (h *Handler) RegisterWorkspaceRoutes(wsGroup *gin.RouterGroup) {
	wsGroup.POST("/notifications/sync-deadlines", h.syncWorkspaceDeadlines)
}

func (h *Handler) RegisterCronRoutes(api *gin.RouterGroup) {
	api.POST("/internal/reminders/process", h.processCron)
}

func (h *Handler) list(c *gin.Context) {
	workspaceID := strings.TrimSpace(c.Query("workspace_id"))
	if workspaceID != "" && !httputil.RequireUUID(c, workspaceID, "workspace_id") {
		return
	}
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
	notifID := c.Param("notificationId")
	if !httputil.RequireUUID(c, notifID, "notificationId") {
		return
	}
	n, err := h.svc.MarkRead(c.Request.Context(), auth.UserID(c), notifID)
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
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		httputil.BadRequest(c, "validation_error", "invalid JSON payload")
		return
	}
	wsID := strings.TrimSpace(req.WorkspaceID)
	if wsID != "" && !httputil.RequireUUID(c, wsID, "workspace_id") {
		return
	}
	updated, err := h.svc.MarkAllRead(c.Request.Context(), auth.UserID(c), wsID)
	if err != nil {
		httputil.InternalError(c, "failed to mark notifications read")
		return
	}
	httputil.JSON(c, http.StatusOK, gin.H{"updated_count": updated})
}

func (h *Handler) vapidPublicKey(c *gin.Context) {
	pub := h.svc.VAPIDPublicKey()
	if pub == "" {
		httputil.Error(c, http.StatusServiceUnavailable, "push_unconfigured", "web push is not initialized", nil)
		return
	}
	httputil.JSON(c, http.StatusOK, gin.H{"public_key": pub})
}

func (h *Handler) subscribePush(c *gin.Context) {
	var req PushSubscriptionInput
	if err := c.ShouldBindJSON(&req); err != nil {
		httputil.BadRequest(c, "validation_error", "invalid JSON payload")
		return
	}
	req.Endpoint = strings.TrimSpace(req.Endpoint)
	req.Keys.P256DH = strings.TrimSpace(req.Keys.P256DH)
	req.Keys.Auth = strings.TrimSpace(req.Keys.Auth)
	if err := webpush.ValidateEndpoint(req.Endpoint); err != nil {
		httputil.BadRequest(c, "validation_error", err.Error())
		return
	}
	if err := webpush.ValidateSubscriptionKeys(req.Keys.P256DH, req.Keys.Auth); err != nil {
		httputil.BadRequest(c, "validation_error", err.Error())
		return
	}
	if err := h.svc.UpsertPushSubscription(c.Request.Context(), auth.UserID(c), req.Endpoint, req.Keys.P256DH, req.Keys.Auth, c.Request.UserAgent()); err != nil {
		switch {
		case errors.Is(err, ErrPushEndpointConflict):
			httputil.Conflict(c, "push_endpoint_conflict", err.Error())
		case errors.Is(err, ErrPushQuotaExceeded):
			httputil.Conflict(c, "push_quota_exceeded", err.Error())
		default:
			httputil.InternalError(c, "failed to save push subscription")
		}
		return
	}
	httputil.JSON(c, http.StatusCreated, gin.H{"subscribed": true})
}

func (h *Handler) unsubscribePush(c *gin.Context) {
	var req struct {
		Endpoint string `json:"endpoint"`
	}
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		httputil.BadRequest(c, "validation_error", "invalid JSON payload")
		return
	}
	if err := h.svc.DeletePushSubscription(c.Request.Context(), auth.UserID(c), strings.TrimSpace(req.Endpoint)); err != nil {
		httputil.InternalError(c, "failed to remove push subscription")
		return
	}
	httputil.JSON(c, http.StatusOK, gin.H{"unsubscribed": true})
}

func (h *Handler) testPush(c *gin.Context) {
	sent, err := h.svc.SendTestPush(c.Request.Context(), auth.UserID(c))
	if err != nil {
		httputil.Error(c, http.StatusServiceUnavailable, "push_unconfigured", err.Error(), nil)
		return
	}
	httputil.JSON(c, http.StatusOK, gin.H{"sent": sent})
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
