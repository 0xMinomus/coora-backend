package auth

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/gin-gonic/gin"
)

const (
	ContextUserIDKey    = "auth_user_id"
	ContextUserEmailKey = "auth_user_email"
)

// ActiveUserStore verifies whether an authenticated user still exists and is not soft-deleted.
type ActiveUserStore interface {
	IsUserActive(ctx context.Context, id string) (bool, error)
}

// EphemeralTicketStore consumes single-use tickets (e.g., 30s ws/media tickets) and returns the owning userID.
type EphemeralTicketStore interface {
	ConsumeEphemeralTicket(ctx context.Context, purpose, plainTicket string) (string, error)
	GetUserByID(ctx context.Context, id string) (User, error)
}

type activeCacheEntry struct {
	active    bool
	expiresAt time.Time
}

// ActiveAuth wraps JWT verification with short-lived active-account checks and immediate deletion invalidation (BE-03).
type ActiveAuth struct {
	tokens  *TokenManager
	store   ActiveUserStore
	tickets EphemeralTicketStore
	ttl     time.Duration
	mu      sync.RWMutex
	cache   map[string]activeCacheEntry
}

func NewActiveAuth(tokens *TokenManager, store ActiveUserStore) *ActiveAuth {
	return &ActiveAuth{
		tokens: tokens,
		store:  store,
		ttl:    5 * time.Second,
		cache:  make(map[string]activeCacheEntry),
	}
}

func (a *ActiveAuth) SetTicketStore(ts EphemeralTicketStore) {
	a.tickets = ts
}

func (a *ActiveAuth) Invalidate(userID string) {
	if a == nil || userID == "" {
		return
	}
	a.mu.Lock()
	a.cache[userID] = activeCacheEntry{active: false, expiresAt: time.Now().Add(time.Hour)}
	a.mu.Unlock()
}

func (a *ActiveAuth) RequireAuth() gin.HandlerFunc {
	return requireAuth(a.tokens, false, a)
}

func (a *ActiveAuth) RequireAuthAllowQuery() gin.HandlerFunc {
	return requireAuth(a.tokens, true, a)
}

func (a *ActiveAuth) checkActive(ctx context.Context, userID string) bool {
	if a == nil || a.store == nil {
		return true
	}
	now := time.Now()
	a.mu.RLock()
	entry, ok := a.cache[userID]
	a.mu.RUnlock()
	if ok && now.Before(entry.expiresAt) {
		return entry.active
	}
	active, err := a.store.IsUserActive(ctx, userID)
	if err != nil {
		return false
	}
	a.mu.Lock()
	if len(a.cache) > 5000 {
		a.cache = make(map[string]activeCacheEntry)
	}
	a.cache[userID] = activeCacheEntry{active: active, expiresAt: now.Add(a.ttl)}
	a.mu.Unlock()
	return active
}

// RequireAuth enforces Bearer JWT authentication on protected API routes.
func RequireAuth(tokens *TokenManager) gin.HandlerFunc {
	return requireAuth(tokens, false, nil)
}

// RequireAuthAllowQuery enforces JWT authentication via Bearer header or ?token= query parameter
// (used for browser media/audio playback tags that cannot attach Authorization headers).
func RequireAuthAllowQuery(tokens *TokenManager) gin.HandlerFunc {
	return requireAuth(tokens, true, nil)
}

func requireAuth(tokens *TokenManager, allowQuery bool, active *ActiveAuth) gin.HandlerFunc {
	return func(c *gin.Context) {
		var tokenStr string
		raw := strings.TrimSpace(c.GetHeader("Authorization"))
		if strings.HasPrefix(strings.ToLower(raw), "bearer ") {
			tokenStr = strings.TrimSpace(raw[len("Bearer "):])
		} else if allowQuery {
			if active != nil && active.tickets != nil {
				if ticket := strings.TrimSpace(c.Query("ticket")); ticket != "" {
					uid, err := active.tickets.ConsumeEphemeralTicket(c.Request.Context(), "ws", ticket)
					if err != nil {
						httputil.Unauthorized(c, "unauthenticated", "invalid or expired ticket")
						return
					}
					if !active.checkActive(c.Request.Context(), uid) {
						httputil.Unauthorized(c, "unauthenticated", "user account is inactive or deleted")
						return
					}
					email := ""
					if u, uErr := active.tickets.GetUserByID(c.Request.Context(), uid); uErr == nil {
						email = u.Email
					}
					c.Set(ContextUserIDKey, uid)
					c.Set(ContextUserEmailKey, email)
					c.Next()
					return
				}
			}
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
		if active != nil && !active.checkActive(c.Request.Context(), claims.UserID) {
			httputil.Unauthorized(c, "unauthenticated", "user account is inactive or deleted")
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
