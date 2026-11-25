package server

import (
	"net/http"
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
	r.Use(gin.Logger(), gin.Recovery(), httputil.RequestIDMiddleware(), httputil.CORSMiddleware(d.Config.CORSAllowedOrigins))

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
	d.AuthHandler.RegisterRoutes(api, authMW)
	d.WorkspaceH.RegisterPublicRoutes(api)
	d.GoogleH.RegisterRoutes(api, authMW)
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

	audioWSGroup := api.Group("/workspaces/:workspaceId", auth.RequireAuthAllowQuery(d.TokenManager), workspace.RequireMember(d.WorkspaceRepo))
	d.ChatH.RegisterAudioRoute(audioWSGroup)

	return r
}
