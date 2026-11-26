package config

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// Config holds runtime settings loaded from environment variables.
type Config struct {
	Host               string
	Port               string
	GinMode            string
	CORSAllowedOrigins []string

	DatabaseURL      string
	DirectURL        string
	DBSimpleProtocol bool

	JWTSecret         string
	JWTAccessTTL      time.Duration
	JWTRefreshTTL     time.Duration
	AllowPasswordAuth bool

	TokenEncryptionKey []byte

	LiveKitURL       string
	LiveKitAPIKey    string
	LiveKitAPISecret string

	GoogleClientID             string
	GoogleClientSecret         string
	GoogleRedirectURL          string
	GoogleOAuthSuccessTarget   string
	GoogleLoginSuccessRedirect string

	VAPIDPublicKey  string
	VAPIDPrivateKey string
	VAPIDSubject    string

	CronSecret string
}

// Load reads .env (if present) and parses environment configuration.
func Load() (*Config, error) {
	_ = godotenv.Load()

	cfg := &Config{
		Host:                       strings.TrimSpace(os.Getenv("HOST")),
		Port:                       envOr("PORT", "8080"),
		GinMode:                    envOr("GIN_MODE", "debug"),
		CORSAllowedOrigins:         splitCSV(envOr("CORS_ALLOWED_ORIGINS", "http://localhost:3000,http://127.0.0.1:3000")),
		DatabaseURL:                strings.TrimSpace(os.Getenv("DATABASE_URL")),
		DirectURL:                  strings.TrimSpace(os.Getenv("DIRECT_URL")),
		DBSimpleProtocol:           envBool("DB_SIMPLE_PROTOCOL", true),
		JWTSecret:                  strings.TrimSpace(os.Getenv("JWT_SECRET")),
		JWTAccessTTL:               time.Duration(envInt("JWT_ACCESS_TTL_MINUTES", 60)) * time.Minute,
		JWTRefreshTTL:              time.Duration(envInt("JWT_REFRESH_TTL_HOURS", 168)) * time.Hour,
		AllowPasswordAuth:          envBool("ALLOW_PASSWORD_AUTH", false),
		LiveKitURL:                 strings.TrimSpace(os.Getenv("LIVEKIT_URL")),
		LiveKitAPIKey:              strings.TrimSpace(os.Getenv("LIVEKIT_API_KEY")),
		LiveKitAPISecret:           strings.TrimSpace(os.Getenv("LIVEKIT_API_SECRET")),
		GoogleClientID:             strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_ID")),
		GoogleClientSecret:         strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_SECRET")),
		GoogleRedirectURL:          envOr("GOOGLE_REDIRECT_URL", "http://localhost:8080/auth/google/callback"),
		GoogleOAuthSuccessTarget:   envOr("GOOGLE_OAUTH_SUCCESS_REDIRECT", "http://localhost:3000/workspace"),
		GoogleLoginSuccessRedirect: envOr("GOOGLE_LOGIN_SUCCESS_REDIRECT", "http://localhost:3000/auth/callback"),
		VAPIDPublicKey:             strings.TrimSpace(os.Getenv("VAPID_PUBLIC_KEY")),
		VAPIDPrivateKey:            strings.TrimSpace(os.Getenv("VAPID_PRIVATE_KEY")),
		VAPIDSubject:               envOr("VAPID_SUBJECT", "mailto:admin@coora.tech"),
		CronSecret:                 strings.TrimSpace(os.Getenv("CRON_SECRET")),
	}

	if cfg.JWTSecret == "" {
		return nil, errors.New("JWT_SECRET is required")
	}
	if len(cfg.JWTSecret) < 32 || cfg.JWTSecret == "replace-with-64-char-hex-secret" {
		return nil, errors.New("JWT_SECRET must be at least 32 characters and not a placeholder")
	}

	if rawKey := strings.TrimSpace(os.Getenv("TOKEN_ENCRYPTION_KEY")); rawKey != "" {
		key, err := parse32ByteKey(rawKey)
		if err != nil {
			return nil, fmt.Errorf("invalid TOKEN_ENCRYPTION_KEY: %w", err)
		}
		cfg.TokenEncryptionKey = key
	} else if cfg.GoogleClientID != "" && cfg.GoogleClientSecret != "" {
		return nil, errors.New("TOKEN_ENCRYPTION_KEY is required when Google OAuth is configured")
	}

	return cfg, nil
}

func parse32ByteKey(raw string) ([]byte, error) {
	if b, err := hex.DecodeString(raw); err == nil && len(b) == 32 {
		return b, nil
	}
	if b, err := base64.StdEncoding.DecodeString(raw); err == nil && len(b) == 32 {
		return b, nil
	}
	if len(raw) == 32 {
		return []byte(raw), nil
	}
	return nil, errors.New("must decode to exactly 32 bytes (64 hex chars, 32-byte base64, or 32 ASCII bytes)")
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func envBool(key string, fallback bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	if v == "" {
		return fallback
	}
	return v == "1" || v == "true" || v == "yes"
}

func splitCSV(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
