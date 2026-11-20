package auth

import (
	"errors"
	"net/http"

	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/gin-gonic/gin"
)

type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

func (h *Handler) RegisterRoutes(rg *gin.RouterGroup, authMW gin.HandlerFunc) {
	g := rg.Group("/auth")
	g.POST("/register", h.register)
	g.POST("/login", h.login)
	g.POST("/refresh", h.refresh)
	g.POST("/logout", h.logout)

	protected := g.Group("", authMW)
	protected.GET("/me", h.me)
	protected.PATCH("/me", h.updateMe)
}

func (h *Handler) register(c *gin.Context) {
	var req struct {
		Email       string `json:"email"`
		Password    string `json:"password"`
		DisplayName string `json:"display_name"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httputil.BadRequest(c, "validation_error", "invalid JSON payload")
		return
	}
	res, err := h.svc.Register(c.Request.Context(), req.Email, req.Password, req.DisplayName)
	if err != nil {
		switch {
		case errors.Is(err, ErrEmailTaken):
			httputil.Conflict(c, "email_taken", "email is already registered")
		case errors.Is(err, ErrValidation):
			httputil.BadRequest(c, "validation_error", err.Error())
		default:
			httputil.InternalError(c, "failed to register user")
		}
		return
	}
	httputil.JSON(c, http.StatusCreated, res)
}

func (h *Handler) login(c *gin.Context) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httputil.BadRequest(c, "validation_error", "invalid JSON payload")
		return
	}
	res, err := h.svc.Login(c.Request.Context(), req.Email, req.Password)
	if err != nil {
		if errors.Is(err, ErrInvalidCreds) {
			httputil.Unauthorized(c, "invalid_credentials", "invalid email or password")
			return
		}
		httputil.InternalError(c, "failed to login")
		return
	}
	httputil.JSON(c, http.StatusOK, res)
}

func (h *Handler) refresh(c *gin.Context) {
	var req struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.RefreshToken == "" {
		httputil.BadRequest(c, "validation_error", "refresh_token is required")
		return
	}
	res, err := h.svc.Refresh(c.Request.Context(), req.RefreshToken)
	if err != nil {
		if errors.Is(err, ErrInvalidToken) {
			httputil.Unauthorized(c, "invalid_token", "invalid or expired refresh token")
			return
		}
		httputil.InternalError(c, "failed to refresh session")
		return
	}
	httputil.JSON(c, http.StatusOK, res)
}

func (h *Handler) logout(c *gin.Context) {
	var req struct {
		RefreshToken string `json:"refresh_token"`
	}
	_ = c.ShouldBindJSON(&req)
	if err := h.svc.Logout(c.Request.Context(), req.RefreshToken); err != nil {
		httputil.InternalError(c, "failed to logout")
		return
	}
	httputil.JSON(c, http.StatusOK, gin.H{"logged_out": true})
}

func (h *Handler) me(c *gin.Context) {
	u, err := h.svc.Me(c.Request.Context(), UserID(c))
	if err != nil {
		if errors.Is(err, ErrUserNotFound) {
			httputil.NotFound(c, "not_found", "user not found")
			return
		}
		httputil.InternalError(c, "failed to fetch profile")
		return
	}
	httputil.JSON(c, http.StatusOK, u)
}

func (h *Handler) updateMe(c *gin.Context) {
	var req struct {
		DisplayName string `json:"display_name"`
		AvatarURL   string `json:"avatar_url"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httputil.BadRequest(c, "validation_error", "invalid JSON payload")
		return
	}
	u, err := h.svc.UpdateProfile(c.Request.Context(), UserID(c), req.DisplayName, req.AvatarURL)
	if err != nil {
		if errors.Is(err, ErrUserNotFound) {
			httputil.NotFound(c, "not_found", "user not found")
			return
		}
		httputil.InternalError(c, "failed to update profile")
		return
	}
	httputil.JSON(c, http.StatusOK, u)
}
