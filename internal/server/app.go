package server

import (
	"context"
	"log"
	"time"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/0xMinomus/coora-backend/internal/chat"
	"github.com/0xMinomus/coora-backend/internal/checkin"
	"github.com/0xMinomus/coora-backend/internal/config"
	"github.com/0xMinomus/coora-backend/internal/db"
	"github.com/0xMinomus/coora-backend/internal/google"
	"github.com/0xMinomus/coora-backend/internal/home"
	"github.com/0xMinomus/coora-backend/internal/notification"
	"github.com/0xMinomus/coora-backend/internal/realtime"
	"github.com/0xMinomus/coora-backend/internal/schedule"
	"github.com/0xMinomus/coora-backend/internal/task"
	"github.com/0xMinomus/coora-backend/internal/webpush"
	"github.com/0xMinomus/coora-backend/internal/workspace"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// App bundles the initialized Gin router and underlying GORM database handle.
type App struct {
	Router *gin.Engine
	DB     *gorm.DB
}

// NewApp connects to Supabase PostgreSQL via GORM and wires all Coora HTTP/WS handlers.
func NewApp(ctx context.Context, cfg *config.Config) (*App, error) {
	gdb, err := db.ConnectGORM(ctx, cfg.DatabaseURL, cfg.DBSimpleProtocol)
	if err != nil {
		return nil, err
	}

	tokenMgr := auth.NewTokenManager(cfg.JWTSecret, cfg.JWTAccessTTL, cfg.JWTRefreshTTL)
	authRepo := auth.NewGormRepository(gdb)
	activeAuth := auth.NewActiveAuth(tokenMgr, authRepo)
	activeAuth.SetTicketStore(authRepo)
	authSvc := auth.NewServiceWithOptions(authRepo, tokenMgr, cfg.AllowPasswordAuth, auth.GoogleConfig{
		ClientID:        cfg.GoogleClientID,
		ClientSecret:    cfg.GoogleClientSecret,
		RedirectURL:     cfg.GoogleRedirectURL,
		StateSecret:     []byte(cfg.JWTSecret),
		SuccessRedirect: cfg.GoogleLoginSuccessRedirect,
		AllowedOrigins:  cfg.CORSAllowedOrigins,
	})
	authHandler := auth.NewHandler(authSvc)

	wsRepo := workspace.NewGormRepository(gdb)
	wsHandler := workspace.NewHandler(wsRepo)

	hub := realtime.NewHub()
	lkSigner := realtime.NewLiveKitSigner(cfg.LiveKitURL, cfg.LiveKitAPIKey, cfg.LiveKitAPISecret)
	voiceRepo := realtime.NewGormVoiceRepository(gdb)
	rtHandler := realtime.NewHandler(hub, tokenMgr, wsRepo, lkSigner, voiceRepo)
	rtHandler.SetSecurityOptions(cfg.CORSAllowedOrigins, authRepo, authRepo)
	wsHandler.SetEvictHooks(
		func(wsID, userID string) {
			hub.EvictUser(wsID, userID)
			go lkSigner.RemoveParticipant(context.Background(), wsID, userID)
		},
		func(wsID string) {
			hub.EvictWorkspace(wsID)
			go lkSigner.DeleteRoom(context.Background(), wsID)
		},
	)
	authHandler.SetPostDeleteHook(func(userID string) {
		activeAuth.Invalidate(userID)
		hub.EvictAllForUser(userID)
	})

	notifRepo := notification.NewGormRepository(gdb)
	notifSvc := notification.NewService(notifRepo)
	var pushClient *webpush.Client
	if keys, kErr := notifRepo.EnsureVAPIDKeys(ctx, cfg.VAPIDPublicKey, cfg.VAPIDPrivateKey); kErr != nil {
		log.Printf("webpush init skipped: %v", kErr)
	} else if cli, cErr := webpush.NewClient(keys, cfg.VAPIDSubject); cErr != nil {
		log.Printf("webpush client init skipped: %v", cErr)
	} else {
		pushClient = cli
	}
	notifSvc.SetRealtimeAndPush(hub, pushClient)
	notifHandler := notification.NewHandler(notifSvc, cfg.CronSecret)

	taskRepo := task.NewGormRepository(gdb)
	taskHandler := task.NewHandlerWithHook(taskRepo, hub, NewTaskNotificationHook(notifSvc))

	checkinRepo := checkin.NewGormRepository(gdb)
	checkinHandler := checkin.NewHandler(checkinRepo, notifSvc, hub)

	chatRepo := chat.NewGormRepository(gdb)
	chatHandler := chat.NewHandler(chatRepo, hub)
	chatHandler.SetMessageHook(func(mCtx context.Context, msg chat.Message) {
		preview := msg.Content
		switch msg.MessageType {
		case "voice_note":
			if preview == "" {
				preview = "Sent a voice note"
			}
		case "image":
			if preview == "" {
				preview = "Sent a photo"
			}
		case "document":
			if preview == "" {
				preview = "Sent a document: " + msg.AttachmentName
			}
		case "audio":
			if preview == "" {
				preview = "Sent an audio file"
			}
		}
		if len(preview) > 140 {
			preview = preview[:137] + "..."
		}
		notifSvc.NotifyWorkspaceChat(mCtx, msg.WorkspaceID, msg.SenderID, msg.SenderName, msg.Channel, preview)
	})

	schedRepo := schedule.NewGormRepository(gdb)
	schedHandler := schedule.NewHandler(schedRepo, hub)

	homeRepo := home.NewGormRepository(gdb)
	homeHandler := home.NewHandler(homeRepo)

	googleRepo := google.NewGormRepository(gdb)
	googleSvc := google.NewService(google.ServiceConfig{
		ClientID:     cfg.GoogleClientID,
		ClientSecret: cfg.GoogleClientSecret,
		RedirectURL:  cfg.GoogleRedirectURL,
		StateSecret:  []byte(cfg.JWTSecret),
		TokenEncKey:  cfg.TokenEncryptionKey,
	}, googleRepo)
	googleHandler := google.NewHandler(googleSvc, hub, cfg.GoogleOAuthSuccessTarget)

	router := NewRouter(Deps{
		Config:        cfg,
		TokenManager:  tokenMgr,
		ActiveAuth:    activeAuth,
		AuthHandler:   authHandler,
		WorkspaceRepo: wsRepo,
		WorkspaceH:    wsHandler,
		TaskH:         taskHandler,
		ChatH:         chatHandler,
		ScheduleH:     schedHandler,
		RealtimeH:     rtHandler,
		GoogleH:       googleHandler,
		NotificationH: notifHandler,
		CheckinH:      checkinHandler,
		HomeH:         homeHandler,
		DBHealthCheck: func() error {
			pCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			return db.Ping(pCtx, gdb)
		},
	})

	return &App{Router: router, DB: gdb}, nil
}
