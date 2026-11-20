package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/0xMinomus/coora-backend/internal/chat"
	"github.com/0xMinomus/coora-backend/internal/config"
	"github.com/0xMinomus/coora-backend/internal/db"
	"github.com/0xMinomus/coora-backend/internal/google"
	"github.com/0xMinomus/coora-backend/internal/realtime"
	"github.com/0xMinomus/coora-backend/internal/schedule"
	"github.com/0xMinomus/coora-backend/internal/server"
	"github.com/0xMinomus/coora-backend/internal/task"
	"github.com/0xMinomus/coora-backend/internal/workspace"
	"github.com/0xMinomus/coora-backend/migrations"
)

func main() {
	autoMigrate := flag.Bool("migrate", false, "apply SQL up migrations before starting server")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.ConnectPool(ctx, cfg.DatabaseURL, cfg.DBSimpleProtocol)
	if err != nil {
		log.Fatalf("postgres connect: %v", err)
	}
	defer pool.Close()

	if *autoMigrate {
		migURL := cfg.DirectURL
		if migURL != "" && migURL != cfg.DatabaseURL {
			migPool, err := db.ConnectPool(ctx, migURL, false)
			if err != nil {
				log.Fatalf("migration connect: %v", err)
			}
			applied, err := db.ApplyUpMigrations(ctx, migPool, migrations.FS)
			migPool.Close()
			if err != nil {
				log.Fatalf("migrations: %v", err)
			}
			if len(applied) > 0 {
				log.Printf("applied migrations: %v", applied)
			}
		} else {
			applied, err := db.ApplyUpMigrations(ctx, pool, migrations.FS)
			if err != nil {
				log.Fatalf("migrations: %v", err)
			}
			if len(applied) > 0 {
				log.Printf("applied migrations: %v", applied)
			}
		}
	}

	tokenMgr := auth.NewTokenManager(cfg.JWTSecret, cfg.JWTAccessTTL, cfg.JWTRefreshTTL)
	authRepo := auth.NewPostgresRepository(pool)
	authSvc := auth.NewService(authRepo, tokenMgr)
	authHandler := auth.NewHandler(authSvc)

	wsRepo := workspace.NewPostgresRepository(pool)
	wsHandler := workspace.NewHandler(wsRepo)

	hub := realtime.NewHub()
	lkSigner := realtime.NewLiveKitSigner(cfg.LiveKitURL, cfg.LiveKitAPIKey, cfg.LiveKitAPISecret)
	voiceRepo := realtime.NewPostgresVoiceRepository(pool)
	rtHandler := realtime.NewHandler(hub, tokenMgr, wsRepo, lkSigner, voiceRepo)

	taskRepo := task.NewPostgresRepository(pool)
	taskHandler := task.NewHandler(taskRepo, hub)

	chatRepo := chat.NewPostgresRepository(pool)
	chatHandler := chat.NewHandler(chatRepo, hub)

	schedRepo := schedule.NewPostgresRepository(pool)
	schedHandler := schedule.NewHandler(schedRepo, hub)

	googleRepo := google.NewPostgresRepository(pool)
	googleSvc := google.NewService(google.ServiceConfig{
		ClientID:     cfg.GoogleClientID,
		ClientSecret: cfg.GoogleClientSecret,
		RedirectURL:  cfg.GoogleRedirectURL,
		StateSecret:  []byte(cfg.JWTSecret),
		TokenEncKey:  cfg.TokenEncryptionKey,
	}, googleRepo)
	googleHandler := google.NewHandler(googleSvc, hub, cfg.GoogleOAuthSuccessTarget)

	router := server.NewRouter(server.Deps{
		Config:        cfg,
		TokenManager:  tokenMgr,
		AuthHandler:   authHandler,
		WorkspaceRepo: wsRepo,
		WorkspaceH:    wsHandler,
		TaskH:         taskHandler,
		ChatH:         chatHandler,
		ScheduleH:     schedHandler,
		RealtimeH:     rtHandler,
		GoogleH:       googleHandler,
		DBHealthCheck: func() error {
			pCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			return pool.Ping(pCtx)
		},
	})

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("coora-backend listening on :%s", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen: %v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("graceful shutdown error: %v", err)
	}
}
