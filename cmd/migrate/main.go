package main

import (
	"context"
	"log"
	"time"

	"github.com/0xMinomus/coora-backend/internal/config"
	"github.com/0xMinomus/coora-backend/internal/db"
	"github.com/0xMinomus/coora-backend/migrations"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	migURL := cfg.DirectURL
	if migURL == "" {
		migURL = cfg.DatabaseURL
	}
	gdb, err := db.ConnectGORM(ctx, migURL, false)
	if err != nil {
		log.Fatalf("postgres connect: %v", err)
	}
	defer func() { _ = db.Close(gdb) }()

	applied, err := db.ApplyUpMigrations(ctx, gdb, migrations.FS)
	if err != nil {
		log.Fatalf("apply migrations: %v", err)
	}
	if len(applied) == 0 {
		log.Println("database already up to date")
		return
	}
	log.Printf("applied migrations: %v", applied)
}
