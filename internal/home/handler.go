package home

import (
	"net/http"
	"strings"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/gin-gonic/gin"
)

type Handler struct {
	repo Repository
}

func NewHandler(repo Repository) *Handler {
	return &Handler{repo: repo}
}

func (h *Handler) RegisterRoutes(protected *gin.RouterGroup) {
	protected.GET("/home", h.getSummary)
}

func (h *Handler) getSummary(c *gin.Context) {
	userID := auth.UserID(c)
	if userID == "" {
		httputil.Unauthorized(c, "unauthenticated", "authentication required")
		return
	}
	includeCompleted := strings.EqualFold(strings.TrimSpace(c.Query("include_completed")), "true")
	summary, err := h.repo.GetSummary(c.Request.Context(), userID, includeCompleted)
	if err != nil {
		httputil.InternalError(c, "failed to load home summary")
		return
	}
	httputil.JSON(c, http.StatusOK, summary)
}
