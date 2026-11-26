package server

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/0xMinomus/coora-backend/internal/chat"
	"github.com/0xMinomus/coora-backend/internal/checkin"
	"github.com/0xMinomus/coora-backend/internal/config"
	"github.com/0xMinomus/coora-backend/internal/google"
	"github.com/0xMinomus/coora-backend/internal/home"
	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/0xMinomus/coora-backend/internal/notification"
	"github.com/0xMinomus/coora-backend/internal/realtime"
	"github.com/0xMinomus/coora-backend/internal/schedule"
	"github.com/0xMinomus/coora-backend/internal/task"
	"github.com/0xMinomus/coora-backend/internal/workspace"
	"github.com/gin-gonic/gin"
)

type Deps struct {
	Config        *config.Config
	TokenManager  *auth.TokenManager
	ActiveAuth    *auth.ActiveAuth
	AuthHandler   *auth.Handler
	WorkspaceRepo workspace.Repository
	WorkspaceH    *workspace.Handler
	TaskH         *task.Handler
	ChatH         *chat.Handler
	ScheduleH     *schedule.Handler
	RealtimeH     *realtime.Handler
	GoogleH       *google.Handler
	NotificationH *notification.Handler
	CheckinH      *checkin.Handler
	HomeH         *home.Handler
	DBHealthCheck func() error
}

func NewRouter(d Deps) *gin.Engine {
	gin.SetMode(d.Config.GinMode)
	r := gin.New()
	_ = r.SetTrustedProxies([]string{"127.0.0.1", "::1"})
	r.Use(
		redactedLogger(),
		gin.Recovery(),
		httputil.RequestIDMiddleware(),
		httputil.SecurityHeadersMiddleware(),
		httputil.CORSMiddleware(d.Config.CORSAllowedOrigins),
		httputil.MaxBodyBytesMiddleware(64<<10),
	)

	// Shared Google OAuth callback URI: routes login states to AuthHandler and Drive-link states to GoogleHandler.
	r.GET("/auth/google/callback", func(c *gin.Context) {
		if auth.IsGoogleLoginState([]byte(d.Config.JWTSecret), c.Query("state")) {
			d.AuthHandler.GoogleLoginCallback(c)
			return
		}
		d.GoogleH.CallbackHandler()(c)
	})

	api := r.Group("/api/v1")
	api.GET("/health", func(c *gin.Context) {
		dbStatus := "ok"
		statusCode := http.StatusOK
		if d.DBHealthCheck != nil {
			if err := d.DBHealthCheck(); err != nil {
				dbStatus = "unreachable"
				statusCode = http.StatusServiceUnavailable
			}
		}
		httputil.JSON(c, statusCode, gin.H{
			"status": "ok",
			"db":     dbStatus,
			"time":   time.Now().UTC(),
		})
	})

	authMW := auth.RequireAuth(d.TokenManager)
	audioAuthMW := auth.RequireAuthAllowQuery(d.TokenManager)
	if d.ActiveAuth != nil {
		authMW = d.ActiveAuth.RequireAuth()
		audioAuthMW = d.ActiveAuth.RequireAuthAllowQuery()
	}
	authLimiter := httputil.NewRateLimiter(60, 30)
	rateLimitedAuth := api.Group("", authLimiter.Middleware())
	d.AuthHandler.RegisterRoutes(rateLimitedAuth, authMW)
	d.WorkspaceH.RegisterPublicRoutes(rateLimitedAuth)
	d.GoogleH.RegisterRoutes(rateLimitedAuth, authMW)
	d.RealtimeH.RegisterWSRoute(api)
	if d.NotificationH != nil {
		d.NotificationH.RegisterCronRoutes(api)
	}

	protected := api.Group("", authMW)
	d.WorkspaceH.RegisterRootRoutes(protected)
	if d.NotificationH != nil {
		d.NotificationH.RegisterUserRoutes(protected)
	}
	if d.HomeH != nil {
		d.HomeH.RegisterRoutes(protected)
	}

	wsGroup := protected.Group("/workspaces/:workspaceId", workspace.RequireMember(d.WorkspaceRepo))
	d.WorkspaceH.RegisterWorkspaceRoutes(wsGroup)
	d.TaskH.RegisterRoutes(wsGroup)
	d.ChatH.RegisterRoutes(wsGroup)
	d.ScheduleH.RegisterRoutes(wsGroup)
	d.RealtimeH.RegisterVoiceRoutes(wsGroup)
	d.GoogleH.RegisterWorkspaceRoutes(wsGroup)
	if d.NotificationH != nil {
		d.NotificationH.RegisterWorkspaceRoutes(wsGroup)
	}
	if d.CheckinH != nil {
		d.CheckinH.RegisterRoutes(wsGroup)
	}

	audioWSGroup := api.Group("/workspaces/:workspaceId", audioAuthMW, workspace.RequireMember(d.WorkspaceRepo))
	d.ChatH.RegisterAudioRoute(audioWSGroup)

	return r
}

func redactedLogger() gin.HandlerFunc {
	return gin.LoggerWithFormatter(func(param gin.LogFormatterParams) string {
		path := sanitizeLogPath(param.Path)
		return fmt.Sprintf("[GIN] %s | %3d | %13v | %15s | %-7s %q\n%s",
			param.TimeStamp.Format("2006/01/02 - 15:04:05"),
			param.StatusCode,
			param.Latency,
			param.ClientIP,
			param.Method,
			path,
			param.ErrorMessage,
		)
	})
}

func sanitizeLogPath(rawPath string) string {
	idx := strings.IndexByte(rawPath, '?')
	if idx < 0 {
		return rawPath
	}
	base := rawPath[:idx]
	q, err := url.ParseQuery(rawPath[idx+1:])
	if err != nil {
		return base + "?[redacted]"
	}
	for _, sensitive := range []string{"token", "ticket", "code", "state", "refresh_token", "access_token"} {
		if q.Has(sensitive) {
			q.Set(sensitive, "REDACTED")
		}
	}
	encoded := q.Encode()
	if encoded == "" {
		return base
	}
	return base + "?" + encoded
}
