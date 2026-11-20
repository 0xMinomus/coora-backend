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

func RequireAuth(tokens *TokenManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		raw := strings.TrimSpace(c.GetHeader("Authorization"))
		if !strings.HasPrefix(strings.ToLower(raw), "bearer ") {
			httputil.Unauthorized(c, "unauthenticated", "missing or invalid Authorization Bearer header")
			return
		}
		tokenStr := strings.TrimSpace(raw[len("Bearer "):])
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
