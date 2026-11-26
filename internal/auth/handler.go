package auth

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"

	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/gin-gonic/gin"
)

const oauthLoginCookieName = "coora_oauth_login"

type Handler struct {
	svc      *Service
	onDelete func(userID string)
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// SetPostDeleteHook registers a callback run after an account is soft-deleted (e.g. evicting live sockets and auth cache).
func (h *Handler) SetPostDeleteHook(fn func(userID string)) {
	h.onDelete = fn
}

func (h *Handler) RegisterRoutes(rg *gin.RouterGroup, authMW gin.HandlerFunc) {
	g := rg.Group("/auth")
	g.POST("/google", h.googleIDTokenLogin)
	g.GET("/google/url", h.googleLoginURL)
	g.GET("/google/start", h.googleLoginStart)
	g.POST("/google/exchange", h.googleLoginExchange)
	g.GET("/google/callback", h.GoogleLoginCallback)

	g.POST("/register", h.register)
	g.POST("/login", h.login)
	g.POST("/refresh", h.refresh)
	g.POST("/logout", h.logout)

	protected := g.Group("", authMW)
	protected.GET("/me", h.me)
	protected.PATCH("/me", h.updateMe)
	protected.DELETE("/me", h.deleteMe)
	protected.GET("/username/check", h.checkUsername)
	protected.POST("/ws-ticket", h.issueWSTicket)
}

func (h *Handler) googleIDTokenLogin(c *gin.Context) {
	var req struct {
		IDToken string `json:"id_token"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.IDToken) == "" {
		httputil.BadRequest(c, "validation_error", "id_token is required")
		return
	}
	res, err := h.svc.LoginWithGoogleIDToken(c.Request.Context(), req.IDToken)
	if err != nil {
		switch {
		case errors.Is(err, ErrGoogleUnconfigured):
			httputil.Error(c, http.StatusServiceUnavailable, "google_unconfigured", err.Error(), nil)
		case errors.Is(err, ErrInvalidGoogleToken):
			httputil.Unauthorized(c, "invalid_google_token", err.Error())
		default:
			httputil.InternalError(c, "failed to authenticate with Google")
		}
		return
	}
	httputil.JSON(c, http.StatusOK, res)
}

func (h *Handler) googleLoginURL(c *gin.Context) {
	httputil.Error(c, http.StatusGone, "endpoint_deprecated", "use GET /api/v1/auth/google/start for browser-bound OAuth login", nil)
}

func isSecureRequest(c *gin.Context) bool {
	return c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https")
}

func setOAuthCookie(c *gin.Context, name, value string, maxAge int) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   isSecureRequest(c),
		SameSite: http.SameSiteLaxMode,
	})
}

func (h *Handler) googleLoginStart(c *gin.Context) {
	method := strings.TrimSpace(c.Query("code_challenge_method"))
	challenge := strings.TrimSpace(c.Query("code_challenge"))
	if method != "" && !strings.EqualFold(method, "S256") {
		httputil.BadRequest(c, "validation_error", "code_challenge_method must be S256")
		return
	}
	if challenge != "" && method == "" {
		httputil.BadRequest(c, "validation_error", "code_challenge_method=S256 is required with code_challenge")
		return
	}

	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		httputil.InternalError(c, "failed to start Google login")
		return
	}
	cookieSecret := base64.RawURLEncoding.EncodeToString(buf)
	authURL, err := h.svc.BuildGoogleLoginURLWithBinding(c.Query("redirect_to"), HashToken(cookieSecret), challenge)
	if err != nil {
		switch {
		case errors.Is(err, ErrGoogleUnconfigured):
			httputil.Error(c, http.StatusServiceUnavailable, "google_unconfigured", err.Error(), nil)
		case errors.Is(err, ErrValidation):
			httputil.BadRequest(c, "validation_error", err.Error())
		default:
			httputil.InternalError(c, "failed to start Google login")
		}
		return
	}
	setOAuthCookie(c, oauthLoginCookieName, cookieSecret, 600)
	c.Redirect(http.StatusFound, authURL)
}

func (h *Handler) GoogleLoginCallback(c *gin.Context) {
	if e := c.Query("error"); e != "" {
		httputil.BadRequest(c, "oauth_denied", "Google login declined")
		return
	}
	cookieSecret, _ := c.Cookie(oauthLoginCookieName)
	setOAuthCookie(c, oauthLoginCookieName, "", -1)

	plainCode, redirectTo, err := h.svc.HandleGoogleLoginCallbackWithBinding(c.Request.Context(), c.Query("code"), c.Query("state"), cookieSecret)
	if err != nil {
		log.Printf("google login callback error: %v", err)
		httputil.BadRequest(c, "google_login_failed", "Google authentication failed")
		return
	}
	if redirectTo != "" {
		sep := "?"
		if strings.Contains(redirectTo, "?") {
			sep = "&"
		}
		c.Redirect(http.StatusFound, redirectTo+sep+"code="+url.QueryEscape(plainCode))
		return
	}
	httputil.JSON(c, http.StatusOK, gin.H{"code": plainCode})
}

func (h *Handler) googleLoginExchange(c *gin.Context) {
	var req struct {
		Code         string `json:"code"`
		CodeVerifier string `json:"code_verifier"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Code) == "" {
		httputil.BadRequest(c, "validation_error", "code is required")
		return
	}
	res, err := h.svc.ExchangeGoogleLoginCode(c.Request.Context(), req.Code, req.CodeVerifier)
	if err != nil {
		if errors.Is(err, ErrInvalidToken) {
			httputil.Unauthorized(c, "invalid_code", "login code is invalid, expired, or already used")
			return
		}
		httputil.InternalError(c, "failed to exchange Google login code")
		return
	}
	httputil.JSON(c, http.StatusOK, res)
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
		case errors.Is(err, ErrAuthDisabled):
			httputil.Forbidden(c, "auth_method_disabled", err.Error())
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
		switch {
		case errors.Is(err, ErrAuthDisabled):
			httputil.Forbidden(c, "auth_method_disabled", err.Error())
		case errors.Is(err, ErrInvalidCreds):
			httputil.Unauthorized(c, "invalid_credentials", "invalid email or password")
		default:
			httputil.InternalError(c, "failed to login")
		}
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
		DisplayName *string `json:"display_name"`
		AvatarURL   *string `json:"avatar_url"`
		Username    *string `json:"username"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httputil.BadRequest(c, "validation_error", "invalid JSON payload")
		return
	}
	if req.DisplayName == nil && req.AvatarURL == nil && req.Username == nil {
		httputil.BadRequest(c, "validation_error", "display_name, avatar_url, or username is required")
		return
	}
	u, err := h.svc.UpdateProfile(c.Request.Context(), UserID(c), req.DisplayName, req.AvatarURL, req.Username)
	if err != nil {
		switch {
		case errors.Is(err, ErrUserNotFound):
			httputil.NotFound(c, "not_found", "user not found")
		case errors.Is(err, ErrUsernameTaken):
			httputil.Conflict(c, "username_taken", err.Error())
		case errors.Is(err, ErrValidation):
			httputil.BadRequest(c, "validation_error", err.Error())
		default:
			httputil.InternalError(c, "failed to update profile")
		}
		return
	}
	httputil.JSON(c, http.StatusOK, u)
}

func (h *Handler) checkUsername(c *gin.Context) {
	norm, available, err := h.svc.CheckUsernameAvailability(c.Request.Context(), UserID(c), c.Query("username"))
	if err != nil {
		if errors.Is(err, ErrValidation) {
			httputil.BadRequest(c, "validation_error", err.Error())
			return
		}
		httputil.InternalError(c, "failed to check username availability")
		return
	}
	httputil.JSON(c, http.StatusOK, gin.H{
		"username":  norm,
		"available": available,
	})
}

func (h *Handler) issueWSTicket(c *gin.Context) {
	ticket, err := h.svc.IssueWSTicket(c.Request.Context(), UserID(c))
	if err != nil {
		httputil.InternalError(c, "failed to issue realtime ticket")
		return
	}
	httputil.JSON(c, http.StatusOK, gin.H{
		"ticket":     ticket,
		"expires_in": 30,
	})
}

func (h *Handler) deleteMe(c *gin.Context) {
	var req struct {
		Email        string `json:"email"`
		ConfirmEmail string `json:"confirm_email"`
	}
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		httputil.BadRequest(c, "validation_error", "invalid JSON payload")
		return
	}
	confirm := strings.TrimSpace(req.ConfirmEmail)
	if confirm == "" {
		confirm = strings.TrimSpace(req.Email)
	}
	uid := UserID(c)
	err := h.svc.DeleteAccount(c.Request.Context(), uid, confirm)
	if err != nil {
		switch {
		case errors.Is(err, ErrUserNotFound):
			httputil.NotFound(c, "not_found", "user not found")
		case errors.Is(err, ErrValidation):
			httputil.BadRequest(c, "validation_error", err.Error())
		case errors.Is(err, ErrLastOwner):
			httputil.Conflict(c, "sole_owner", err.Error())
		default:
			httputil.InternalError(c, "failed to delete account")
		}
		return
	}
	if h.onDelete != nil {
		h.onDelete(uid)
	}
	httputil.JSON(c, http.StatusOK, gin.H{"deleted": true})
}
