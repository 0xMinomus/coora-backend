.PHONY: help run run-migrate migrate build test test-live vet fmt check docker-build vercel-dev vercel-deploy clean

BIN_DIR := bin

help: ## Show available make targets
	@awk 'BEGIN {FS = ":.*##"} /^[a-zA-Z0-9_-]+:.*?##/ { printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

run: ## Run the Go HTTP + WebSocket server locally (loads .env)
	go run ./cmd/api

run-migrate: ## Apply SQL up migrations then start the Go server
	go run ./cmd/api -migrate

migrate: ## Apply SQL up migrations to DIRECT_URL (Supabase session pooler)
	go run ./cmd/migrate

build: ## Compile API and migration binaries into bin/
	mkdir -p $(BIN_DIR)
	go build -o $(BIN_DIR)/coora-api ./cmd/api
	go build -o $(BIN_DIR)/coora-migrate ./cmd/migrate

test: ## Run all unit tests (in-memory & mock)
	go test -count=1 -v ./...

test-live: ## Run end-to-end smoke test against live Supabase PostgreSQL (.env)
	RUN_LIVE_DB_TEST=1 go test -timeout 60s -v ./internal/server -run TestLiveSupabaseSmoke

vet: ## Run go vet across all packages
	go vet ./...

fmt: ## Format all Go source files
	gofmt -w .

check: ## Run fmt check, vet, unit tests, and build
	@test -z "$$(gofmt -l .)" || (echo "Run 'make fmt' — unformatted files:" && gofmt -l . && exit 1)
	go vet ./...
	go test -count=1 ./...
	go build ./...

vercel-dev: ## Run Vercel serverless function locally (requires Vercel CLI)
	vercel dev

vercel-deploy: ## Deploy stateless REST API to Vercel production (requires Vercel CLI)
	vercel --prod

docker-build: ## Build production container image (supports REST + WebSocket + LiveKit)
	docker build -t coora-backend:latest .

clean: ## Remove compiled binaries
	rm -rf $(BIN_DIR)
