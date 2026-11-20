package google

import (
	"errors"
	"net/http"
	"strings"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/0xMinomus/coora-backend/internal/realtime"
	"github.com/gin-gonic/gin"
)

type Handler struct {
	svc           *Service
	broadcaster   realtime.Broadcaster
	successTarget string
}

func NewHandler(svc *Service, broadcaster realtime.Broadcaster, successTarget string) *Handler {
	return &Handler{
		svc:           svc,
		broadcaster:   broadcaster,
		successTarget: successTarget,
	}
}

func (h *Handler) RegisterRoutes(rg *gin.RouterGroup, authMW gin.HandlerFunc) {
	// Callback comes directly from Google browser redirect (no Bearer header).
	rg.GET("/google/oauth/callback", h.oauthCallback)

	g := rg.Group("/google", authMW)
	g.GET("/oauth/url", h.oauthURL)
	g.GET("/oauth/status", h.oauthStatus)
	g.DELETE("/oauth", h.disconnect)
}

// CallbackHandler exposes the OAuth callback so root aliases (e.g. /auth/google/callback) can reuse it.
func (h *Handler) CallbackHandler() gin.HandlerFunc {
	return h.oauthCallback
}

func (h *Handler) RegisterWorkspaceRoutes(wsGroup *gin.RouterGroup) {
	wsGroup.GET("/google/files", h.listFiles)
	wsGroup.POST("/google/files", h.createFile)
	wsGroup.POST("/google/files/link", h.linkFile)
	wsGroup.DELETE("/google/files/:linkId", h.deleteFileLink)
}

func (h *Handler) oauthURL(c *gin.Context) {
	urlStr, err := h.svc.BuildAuthURL(auth.UserID(c))
	if err != nil {
		if errors.Is(err, ErrNotConfigured) {
			httputil.Error(c, http.StatusServiceUnavailable, "google_unconfigured", err.Error(), nil)
			return
		}
		httputil.InternalError(c, "failed to generate Google OAuth URL")
		return
	}
	httputil.JSON(c, http.StatusOK, gin.H{"auth_url": urlStr})
}

func (h *Handler) oauthCallback(c *gin.Context) {
	if e := c.Query("error"); e != "" {
		httputil.BadRequest(c, "oauth_denied", "Google OAuth declined: "+e)
		return
	}
	if _, err := h.svc.HandleCallback(c.Request.Context(), c.Query("code"), c.Query("state")); err != nil {
		httputil.BadRequest(c, "oauth_callback_failed", err.Error())
		return
	}
	if h.successTarget != "" {
		sep := "?"
		if strings.Contains(h.successTarget, "?") {
			sep = "&"
		}
		c.Redirect(http.StatusFound, h.successTarget+sep+"google_connected=1")
		return
	}
	httputil.JSON(c, http.StatusOK, gin.H{"connected": true})
}

func (h *Handler) oauthStatus(c *gin.Context) {
	st, err := h.svc.Status(c.Request.Context(), auth.UserID(c))
	if err != nil {
		httputil.InternalError(c, "failed to check Google OAuth status")
		return
	}
	httputil.JSON(c, http.StatusOK, st)
}

func (h *Handler) disconnect(c *gin.Context) {
	if err := h.svc.Disconnect(c.Request.Context(), auth.UserID(c)); err != nil {
		httputil.InternalError(c, "failed to disconnect Google OAuth")
		return
	}
	httputil.JSON(c, http.StatusOK, gin.H{"disconnected": true})
}

func (h *Handler) listFiles(c *gin.Context) {
	files, err := h.svc.ListFiles(c.Request.Context(), c.Param("workspaceId"))
	if err != nil {
		httputil.InternalError(c, "failed to list workspace Google files")
		return
	}
	httputil.JSON(c, http.StatusOK, files)
}

func (h *Handler) createFile(c *gin.Context) {
	var req struct {
		Title string `json:"title"`
		Type  string `json:"type"` // doc | sheet | slide
		Role  string `json:"role"` // writer | reader
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Title) == "" {
		httputil.BadRequest(c, "validation_error", "title is required")
		return
	}
	wsID := c.Param("workspaceId")
	userID := auth.UserID(c)
	link, err := h.svc.CreateWorkspaceFile(c.Request.Context(), wsID, userID, req.Title, req.Type, req.Role)
	if err != nil {
		switch {
		case errors.Is(err, ErrNotConfigured):
			httputil.Error(c, http.StatusServiceUnavailable, "google_unconfigured", err.Error(), nil)
		case errors.Is(err, ErrNotConnected):
			httputil.Conflict(c, "google_not_connected", err.Error())
		case errors.Is(err, ErrInsufficientScope):
			httputil.Forbidden(c, "insufficient_scope", err.Error())
		case errors.Is(err, ErrInvalidFileType):
			httputil.BadRequest(c, "validation_error", err.Error())
		default:
			httputil.Error(c, http.StatusBadGateway, "google_upstream_error", err.Error(), nil)
		}
		return
	}
	if h.broadcaster != nil {
		h.broadcaster.Broadcast(wsID, "google.file_linked", userID, link)
	}
	httputil.JSON(c, http.StatusCreated, link)
}

func (h *Handler) linkFile(c *gin.Context) {
	var req struct {
		URLOrID string `json:"url_or_id"`
		Type    string `json:"type"`
		Title   string `json:"title"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.URLOrID) == "" {
		httputil.BadRequest(c, "validation_error", "url_or_id is required")
		return
	}
	wsID := c.Param("workspaceId")
	userID := auth.UserID(c)
	link, err := h.svc.LinkExistingFile(c.Request.Context(), wsID, userID, req.URLOrID, req.Type, req.Title)
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidFileType), errors.Is(err, ErrInvalidGoogleURL):
			httputil.BadRequest(c, "validation_error", err.Error())
		default:
			httputil.InternalError(c, "failed to link Google file")
		}
		return
	}
	if h.broadcaster != nil {
		h.broadcaster.Broadcast(wsID, "google.file_linked", userID, link)
	}
	httputil.JSON(c, http.StatusCreated, link)
}

func (h *Handler) deleteFileLink(c *gin.Context) {
	wsID := c.Param("workspaceId")
	linkID := c.Param("linkId")
	if err := h.svc.DeleteFileLink(c.Request.Context(), wsID, linkID); err != nil {
		if errors.Is(err, ErrFileNotFound) {
			httputil.NotFound(c, "not_found", "google file link not found")
			return
		}
		httputil.InternalError(c, "failed to unlink Google file")
		return
	}
	if h.broadcaster != nil {
		h.broadcaster.Broadcast(wsID, "google.file_unlinked", auth.UserID(c), gin.H{"id": linkID})
	}
	httputil.JSON(c, http.StatusOK, gin.H{"deleted": true})
}
