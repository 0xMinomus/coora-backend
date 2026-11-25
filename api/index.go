package handler

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sync"

	"github.com/0xMinomus/coora-backend/internal/config"
	"github.com/0xMinomus/coora-backend/internal/server"
)

var (
	initOnce sync.Once
	appInst  *server.App
	initErr  error
)

func getApp() (*server.App, error) {
	initOnce.Do(func() {
		// Default to release mode in Vercel serverless unless explicitly overridden.
		if os.Getenv("GIN_MODE") == "" {
			_ = os.Setenv("GIN_MODE", "release")
		}
		cfg, err := config.Load()
		if err != nil {
			initErr = err
			return
		}
		appInst, initErr = server.NewApp(context.Background(), cfg)
	})
	return appInst, initErr
}

// Handler is the Vercel Go Serverless Function entrypoint.
// All REST routes (/api/v1/* and /auth/google/callback) are served here;
// stateful WebSocket/LiveKit require a non-serverless host.
func Handler(w http.ResponseWriter, r *http.Request) {
	app, err := getApp()
	if err != nil {
		log.Printf("serverless init failed: %v", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]string{
				"code":    "init_error",
				"message": "service initialization failed",
			},
		})
		return
	}
	app.Router.ServeHTTP(w, r)
}
