package workspace

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/gin-gonic/gin"
)

type Handler struct {
	repo           Repository
	evictUser      func(workspaceID, userID string)
	evictWorkspace func(workspaceID string)
}

func NewHandler(repo Repository) *Handler {
	return &Handler{repo: repo}
}

// SetEvictHooks wires WebSocket eviction callbacks when a member leaves or a workspace is deleted (BE-03).
func (h *Handler) SetEvictHooks(evictUser func(workspaceID, userID string), evictWorkspace func(workspaceID string)) {
	h.evictUser = evictUser
	h.evictWorkspace = evictWorkspace
}

func (h *Handler) RegisterPublicRoutes(api *gin.RouterGroup) {
	api.GET("/invitations/preview", h.previewInvitation)
}

func (h *Handler) RegisterRootRoutes(protected *gin.RouterGroup) {
	protected.GET("/workspaces", h.listWorkspaces)
	protected.POST("/workspaces", h.createWorkspace)
	protected.POST("/invitations/accept", h.acceptInvitation)
}

func (h *Handler) RegisterWorkspaceRoutes(wsGroup *gin.RouterGroup) {
	wsGroup.GET("", h.getWorkspace)
	wsGroup.PATCH("", RequireOwner(), h.updateWorkspace)
	wsGroup.DELETE("", RequireOwner(), h.deleteWorkspace)

	wsGroup.GET("/members", h.listMembers)
	wsGroup.PATCH("/members/:userId", RequireOwner(), h.updateMemberRole)
	wsGroup.DELETE("/members/:userId", h.removeMember)

	wsGroup.GET("/invitations", RequireOwner(), h.listInvitations)
	wsGroup.POST("/invitations", RequireOwner(), h.createInvitation)
	wsGroup.DELETE("/invitations/:invitationId", RequireOwner(), h.revokeInvitation)
}

func (h *Handler) listWorkspaces(c *gin.Context) {
	list, err := h.repo.ListForUser(c.Request.Context(), auth.UserID(c))
	if err != nil {
		httputil.InternalError(c, "failed to list workspaces")
		return
	}
	httputil.JSON(c, http.StatusOK, list)
}

func (h *Handler) createWorkspace(c *gin.Context) {
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Name) == "" {
		httputil.BadRequest(c, "validation_error", "workspace name is required")
		return
	}
	ws, err := h.repo.Create(c.Request.Context(), auth.UserID(c), req.Name, req.Description)
	if err != nil {
		httputil.InternalError(c, "failed to create workspace")
		return
	}
	httputil.JSON(c, http.StatusCreated, ws)
}

func (h *Handler) getWorkspace(c *gin.Context) {
	ws, err := h.repo.GetForUser(c.Request.Context(), c.Param("workspaceId"), auth.UserID(c))
	if err != nil {
		if errors.Is(err, ErrWorkspaceNotFound) {
			httputil.NotFound(c, "not_found", "workspace not found")
			return
		}
		httputil.InternalError(c, "failed to fetch workspace")
		return
	}
	httputil.JSON(c, http.StatusOK, ws)
}

func (h *Handler) updateWorkspace(c *gin.Context) {
	var req struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httputil.BadRequest(c, "validation_error", "invalid JSON payload")
		return
	}
	if req.Name == nil && req.Description == nil {
		httputil.BadRequest(c, "validation_error", "name or description is required")
		return
	}
	if req.Name != nil && strings.TrimSpace(*req.Name) == "" {
		httputil.BadRequest(c, "validation_error", "workspace name cannot be empty")
		return
	}
	ws, err := h.repo.Update(c.Request.Context(), c.Param("workspaceId"), auth.UserID(c), req.Name, req.Description)
	if err != nil {
		if errors.Is(err, ErrWorkspaceNotFound) {
			httputil.NotFound(c, "not_found", "workspace not found")
			return
		}
		httputil.InternalError(c, "failed to update workspace")
		return
	}
	httputil.JSON(c, http.StatusOK, ws)
}

func (h *Handler) deleteWorkspace(c *gin.Context) {
	wsID := c.Param("workspaceId")
	if err := h.repo.Delete(c.Request.Context(), wsID); err != nil {
		if errors.Is(err, ErrWorkspaceNotFound) {
			httputil.NotFound(c, "not_found", "workspace not found")
			return
		}
		httputil.InternalError(c, "failed to delete workspace")
		return
	}
	if h.evictWorkspace != nil {
		h.evictWorkspace(wsID)
	}
	httputil.JSON(c, http.StatusOK, gin.H{"deleted": true})
}

func (h *Handler) listMembers(c *gin.Context) {
	members, err := h.repo.ListMembers(c.Request.Context(), c.Param("workspaceId"))
	if err != nil {
		httputil.InternalError(c, "failed to list members")
		return
	}
	httputil.JSON(c, http.StatusOK, members)
}

func (h *Handler) updateMemberRole(c *gin.Context) {
	targetUserID := c.Param("userId")
	if !httputil.RequireUUID(c, targetUserID, "userId") {
		return
	}
	var req struct {
		Role string `json:"role"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || (req.Role != "owner" && req.Role != "member") {
		httputil.BadRequest(c, "validation_error", "role must be owner or member")
		return
	}
	if err := h.repo.UpdateMemberRole(c.Request.Context(), c.Param("workspaceId"), targetUserID, req.Role); err != nil {
		switch {
		case errors.Is(err, ErrMemberNotFound):
			httputil.NotFound(c, "not_found", "member not found")
		case errors.Is(err, ErrCannotRemoveOwner):
			httputil.Conflict(c, "last_owner", err.Error())
		default:
			httputil.InternalError(c, "failed to update member role")
		}
		return
	}
	httputil.JSON(c, http.StatusOK, gin.H{"updated": true})
}

func (h *Handler) removeMember(c *gin.Context) {
	role, _ := c.Get(ContextRoleKey)
	wsID := c.Param("workspaceId")
	targetID := c.Param("userId")
	if !httputil.RequireUUID(c, targetID, "userId") {
		return
	}
	if role != "owner" && targetID != auth.UserID(c) {
		httputil.Forbidden(c, "forbidden", "only workspace owner can remove other members")
		return
	}
	if err := h.repo.RemoveMember(c.Request.Context(), wsID, targetID); err != nil {
		switch {
		case errors.Is(err, ErrMemberNotFound):
			httputil.NotFound(c, "not_found", "member not found")
		case errors.Is(err, ErrCannotRemoveOwner):
			httputil.Conflict(c, "last_owner", err.Error())
		default:
			httputil.InternalError(c, "failed to remove member")
		}
		return
	}
	if h.evictUser != nil {
		h.evictUser(wsID, targetID)
	}
	httputil.JSON(c, http.StatusOK, gin.H{"removed": true})
}

func (h *Handler) createInvitation(c *gin.Context) {
	var req struct {
		Email         string `json:"email"`
		Role          string `json:"role"`
		ExpiresInHour int    `json:"expires_in_hours"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httputil.BadRequest(c, "validation_error", "invalid JSON payload")
		return
	}
	ttl := 72 * time.Hour
	if req.ExpiresInHour > 0 && req.ExpiresInHour <= 720 {
		ttl = time.Duration(req.ExpiresInHour) * time.Hour
	}
	inv, err := h.repo.CreateInvitation(c.Request.Context(), c.Param("workspaceId"), auth.UserID(c), req.Email, req.Role, ttl)
	if err != nil {
		httputil.InternalError(c, "failed to create invitation")
		return
	}
	httputil.JSON(c, http.StatusCreated, inv)
}

func (h *Handler) listInvitations(c *gin.Context) {
	list, err := h.repo.ListInvitations(c.Request.Context(), c.Param("workspaceId"))
	if err != nil {
		httputil.InternalError(c, "failed to list invitations")
		return
	}
	httputil.JSON(c, http.StatusOK, list)
}

func (h *Handler) revokeInvitation(c *gin.Context) {
	invID := c.Param("invitationId")
	if !httputil.RequireUUID(c, invID, "invitationId") {
		return
	}
	if err := h.repo.RevokeInvitation(c.Request.Context(), c.Param("workspaceId"), invID); err != nil {
		if errors.Is(err, ErrInvitationInvalid) {
			httputil.NotFound(c, "not_found", "active invitation not found")
			return
		}
		httputil.InternalError(c, "failed to revoke invitation")
		return
	}
	httputil.JSON(c, http.StatusOK, gin.H{"revoked": true})
}

func (h *Handler) previewInvitation(c *gin.Context) {
	token := strings.TrimSpace(c.Query("token"))
	if token == "" {
		httputil.BadRequest(c, "validation_error", "token query parameter is required")
		return
	}
	preview, err := h.repo.PreviewInvitation(c.Request.Context(), token)
	if err != nil {
		if errors.Is(err, ErrInvitationInvalid) {
			httputil.NotFound(c, "invalid_invitation", "invitation not found")
			return
		}
		httputil.InternalError(c, "failed to preview invitation")
		return
	}
	httputil.JSON(c, http.StatusOK, preview)
}

func (h *Handler) acceptInvitation(c *gin.Context) {
	var req struct {
		Token string `json:"token"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Token) == "" {
		httputil.BadRequest(c, "validation_error", "invitation token is required")
		return
	}
	ws, err := h.repo.AcceptInvitation(c.Request.Context(), strings.TrimSpace(req.Token), auth.UserID(c), auth.UserEmail(c))
	if err != nil {
		switch {
		case errors.Is(err, ErrInvitationInvalid):
			httputil.BadRequest(c, "invalid_invitation", "invitation is invalid, expired, or already used")
		case errors.Is(err, ErrForbidden):
			httputil.Forbidden(c, "forbidden", "invitation email does not match your account")
		default:
			httputil.InternalError(c, "failed to accept invitation")
		}
		return
	}
	httputil.JSON(c, http.StatusOK, ws)
}
