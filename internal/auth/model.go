package auth

import (
	"errors"
	"time"
)

var (
	ErrEmailTaken         = errors.New("email already registered")
	ErrInvalidCreds       = errors.New("invalid email or password")
	ErrInvalidToken       = errors.New("invalid or expired token")
	ErrUserNotFound       = errors.New("user not found")
	ErrValidation         = errors.New("validation failed")
	ErrAuthDisabled       = errors.New("password authentication is disabled; use Google login")
	ErrGoogleUnconfigured = errors.New("google OAuth is not configured on the server")
	ErrInvalidGoogleToken = errors.New("invalid or unverified Google token")
	ErrLastOwner          = errors.New("transfer ownership or delete your workspaces before deleting your account")
)

type User struct {
	ID           string     `json:"id"`
	Email        string     `json:"email"`
	PasswordHash string     `json:"-"`
	GoogleSub    *string    `json:"-"`
	AuthProvider string     `json:"auth_provider"`
	DisplayName  string     `json:"display_name"`
	AvatarURL    string     `json:"avatar_url"`
	DeletedAt    *time.Time `json:"-"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

type RefreshTokenRecord struct {
	ID              string
	UserID          string
	TokenHash       string
	FamilyID        string
	ExpiresAt       time.Time
	FamilyExpiresAt *time.Time
	RevokedAt       *time.Time
	CreatedAt       time.Time
}

type GoogleLoginCodeRecord struct {
	ID            string
	CodeHash      string
	UserID        string
	CodeChallenge string
	ExpiresAt     time.Time
	UsedAt        *time.Time
	CreatedAt     time.Time
}

type AuthResult struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	TokenType    string    `json:"token_type"`
	ExpiresAt    time.Time `json:"expires_at"`
	User         User      `json:"user"`
}
