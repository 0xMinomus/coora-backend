package auth

import (
	"strings"

	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/gin-gonic/gin"
)

const (
	ContextUserIDKey    = "auth_user_id"
	ContextUserEmailKey = "auth_user_email"
)

// RequireAuth enforces Bearer JWT authentication on protected API routes.
func RequireAuth(tokens *TokenManager) gin.HandlerFunc {
	return requireAuth(tokens, false)
}

// RequireAuthAllowQuery enforces JWT authentication via Bearer header or ?token= query parameter
// (used for browser media/audio playback tags that cannot attach Authorization headers).
func RequireAuthAllowQuery(tokens *TokenManager) gin.HandlerFunc {
	return requireAuth(tokens, true)
}

func requireAuth(tokens *TokenManager, allowQuery bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		var tokenStr string
		raw := strings.TrimSpace(c.GetHeader("Authorization"))
		if strings.HasPrefix(strings.ToLower(raw), "bearer ") {
			tokenStr = strings.TrimSpace(raw[len("Bearer "):])
		} else if allowQuery {
			tokenStr = strings.TrimSpace(c.Query("token"))
		}
		if tokenStr == "" {
			httputil.Unauthorized(c, "unauthenticated", "missing or invalid Authorization Bearer header")
			return
		}
		claims, err := tokens.ParseAccessToken(tokenStr)
		if err != nil {
			httputil.Unauthorized(c, "unauthenticated", "invalid or expired access token")
			return
		}
		c.Set(ContextUserIDKey, claims.UserID)
		c.Set(ContextUserEmailKey, claims.Email)
		c.Next()
	}
}

func UserID(c *gin.Context) string {
	v, _ := c.Get(ContextUserIDKey)
	s, _ := v.(string)
	return s
}

func UserEmail(c *gin.Context) string {
	v, _ := c.Get(ContextUserEmailKey)
	s, _ := v.(string)
	return s
}
