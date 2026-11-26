package auth

import (
	"errors"
	"regexp"
	"strings"
	"time"
)

var (
	ErrEmailTaken         = errors.New("email already registered")
	ErrUsernameTaken      = errors.New("username is already taken")
	ErrInvalidCreds       = errors.New("invalid email or password")
	ErrInvalidToken       = errors.New("invalid or expired token")
	ErrUserNotFound       = errors.New("user not found")
	ErrValidation         = errors.New("validation failed")
	ErrAuthDisabled       = errors.New("password authentication is disabled; use Google login")
	ErrGoogleUnconfigured = errors.New("google OAuth is not configured on the server")
	ErrInvalidGoogleToken = errors.New("invalid or unverified Google token")
	ErrLastOwner          = errors.New("transfer ownership or delete your workspaces before deleting your account")

	usernamePattern = regexp.MustCompile(`^[a-z0-9._]{3,20}$`)
)

// NormalizeUsername trims whitespace/optional '@' prefix, lowercases, and enforces 3..20 [a-z0-9._].
func NormalizeUsername(raw string) (string, error) {
	cleaned := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "@"))
	if !usernamePattern.MatchString(cleaned) {
		return "", errors.New("username must be 3-20 lowercase letters, numbers, dots, or underscores")
	}
	return cleaned, nil
}

func baseUsernameFromEmail(email string) string {
	local := strings.ToLower(strings.SplitN(strings.TrimSpace(email), "@", 2)[0])
	var b strings.Builder
	for i := 0; i < len(local) && b.Len() < 20; i++ {
		ch := local[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '.' || ch == '_' {
			b.WriteByte(ch)
		}
	}
	res := b.String()
	if res == "" {
		res = "user"
	}
	for len(res) < 3 {
		res += "0"
	}
	if len(res) > 20 {
		res = res[:20]
	}
	return res
}

type User struct {
	ID                string     `json:"id"`
	Email             string     `json:"email"`
	PasswordHash      string     `json:"-"`
	GoogleSub         *string    `json:"-"`
	AuthProvider      string     `json:"auth_provider"`
	Username          string     `json:"username"`
	UsernameChangedAt *time.Time `json:"username_changed_at,omitempty"`
	DisplayName       string     `json:"display_name"`
	AvatarURL         string     `json:"avatar_url"`
	DeletedAt         *time.Time `json:"-"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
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
