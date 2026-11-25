package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/0xMinomus/coora-backend/internal/config"
	"github.com/0xMinomus/coora-backend/internal/db"
	"github.com/0xMinomus/coora-backend/internal/server"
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

	if *autoMigrate || os.Getenv("AUTO_MIGRATE") == "true" {
		migURL := cfg.DirectURL
		if migURL == "" {
			migURL = cfg.DatabaseURL
		}
		migDB, err := db.ConnectGORM(ctx, migURL, false)
		if err != nil {
			log.Fatalf("migration connect: %v", err)
		}
		applied, err := db.ApplyUpMigrations(ctx, migDB, migrations.FS)
		_ = db.Close(migDB)
		if err != nil {
			log.Fatalf("migrations: %v", err)
		}
		if len(applied) > 0 {
			log.Printf("applied migrations: %v", applied)
		}
	}

	app, err := server.NewApp(ctx, cfg)
	if err != nil {
		log.Fatalf("init app: %v", err)
	}
	defer func() { _ = db.Close(app.DB) }()

	addr := ":" + cfg.Port
	if cfg.Host != "" {
		addr = net.JoinHostPort(cfg.Host, cfg.Port)
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           app.Router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		log.Printf("coora-backend listening on %s", addr)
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
