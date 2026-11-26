package google

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/0xMinomus/coora-backend/internal/realtime"
	"github.com/gin-gonic/gin"
)

const oauthDriveCookieName = "coora_oauth_drive"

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
	// Browser navigation endpoints (no Bearer header required; /start uses a single-use ticket).
	rg.GET("/google/oauth/callback", h.oauthCallback)
	rg.GET("/google/oauth/start", h.oauthStart)

	g := rg.Group("/google", authMW)
	g.POST("/oauth/ticket", h.oauthTicket)
	g.GET("/oauth/url", h.oauthURL)
	g.GET("/oauth/status", h.oauthStatus)
	g.DELETE("/oauth", h.disconnect)
}

func isSecureRequest(c *gin.Context) bool {
	return c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https")
}

func setDriveOAuthCookie(c *gin.Context, value string, maxAge int) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     oauthDriveCookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   isSecureRequest(c),
		SameSite: http.SameSiteLaxMode,
	})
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

func (h *Handler) oauthTicket(c *gin.Context) {
	ticket, err := h.svc.CreateOAuthTicket(c.Request.Context(), auth.UserID(c))
	if err != nil {
		if errors.Is(err, ErrNotConfigured) {
			httputil.Error(c, http.StatusServiceUnavailable, "google_unconfigured", err.Error(), nil)
			return
		}
		httputil.InternalError(c, "failed to issue Google OAuth ticket")
		return
	}
	httputil.JSON(c, http.StatusOK, gin.H{
		"ticket":     ticket,
		"start_url":  "/api/v1/google/oauth/start?ticket=" + ticket,
		"expires_in": 120,
	})
}

func (h *Handler) oauthURL(c *gin.Context) {
	httputil.Error(c, http.StatusGone, "endpoint_deprecated", "use POST /api/v1/google/oauth/ticket and open GET /api/v1/google/oauth/start?ticket=...", nil)
}

func (h *Handler) oauthStart(c *gin.Context) {
	ticket := strings.TrimSpace(c.Query("ticket"))
	userID := ""
	if ticket != "" {
		uid, err := h.svc.ConsumeOAuthTicket(c.Request.Context(), ticket)
		if err != nil {
			httputil.Unauthorized(c, "invalid_ticket", "invalid or expired Google OAuth ticket")
			return
		}
		userID = uid
	} else if auth.UserID(c) != "" {
		userID = auth.UserID(c)
	} else {
		httputil.Unauthorized(c, "unauthenticated", "ticket query parameter is required")
		return
	}

	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		httputil.InternalError(c, "failed to start Google OAuth")
		return
	}
	cookieSecret := base64.RawURLEncoding.EncodeToString(buf)
	urlStr, err := h.svc.BuildAuthURLWithBinding(c.Request.Context(), userID, hashOpaque(cookieSecret))
	if err != nil {
		if errors.Is(err, ErrNotConfigured) {
			httputil.Error(c, http.StatusServiceUnavailable, "google_unconfigured", err.Error(), nil)
			return
		}
		httputil.InternalError(c, "failed to start Google OAuth")
		return
	}
	setDriveOAuthCookie(c, cookieSecret, 600)
	c.Redirect(http.StatusFound, urlStr)
}

func (h *Handler) oauthCallback(c *gin.Context) {
	if e := c.Query("error"); e != "" {
		httputil.BadRequest(c, "oauth_denied", "Google OAuth declined")
		return
	}
	cookieSecret, _ := c.Cookie(oauthDriveCookieName)
	setDriveOAuthCookie(c, "", -1)

	if _, err := h.svc.HandleCallbackWithBinding(c.Request.Context(), c.Query("code"), c.Query("state"), cookieSecret); err != nil {
		log.Printf("google drive oauth callback error: %v", err)
		if errors.Is(err, ErrGoogleEmailMismatch) {
			httputil.Forbidden(c, "google_email_mismatch", err.Error())
			return
		}
		httputil.BadRequest(c, "oauth_callback_failed", "Google OAuth callback failed")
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
		Type  string `json:"type"` // doc | sheet | slide | form | note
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
			log.Printf("google createFile upstream error: %v", err)
			httputil.Error(c, http.StatusBadGateway, "google_upstream_error", "failed to create file in Google Drive", nil)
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
	if !httputil.RequireUUID(c, linkID, "linkId") {
		return
	}
	role, _ := c.Get("workspace_role")
	roleStr, _ := role.(string)
	if err := h.svc.DeleteFileLink(c.Request.Context(), wsID, linkID, auth.UserID(c), roleStr); err != nil {
		switch {
		case errors.Is(err, ErrFileNotFound):
			httputil.NotFound(c, "not_found", "google file link not found")
		case errors.Is(err, ErrForbidden):
			httputil.Forbidden(c, "forbidden", "only workspace owner or the file uploader can unlink this file")
		default:
			httputil.InternalError(c, "failed to unlink Google file")
		}
		return
	}
	if h.broadcaster != nil {
		h.broadcaster.Broadcast(wsID, "google.file_unlinked", auth.UserID(c), gin.H{"id": linkID})
	}
	httputil.JSON(c, http.StatusOK, gin.H{"deleted": true})
}
