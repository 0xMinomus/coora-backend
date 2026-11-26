package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/google/uuid"
)

type Service struct {
	repo              Repository
	tokens            *TokenManager
	allowPasswordAuth bool
	googleCfg         GoogleConfig
	httpClient        *http.Client
}

func NewService(repo Repository, tokens *TokenManager) *Service {
	return NewServiceWithOptions(repo, tokens, true, GoogleConfig{})
}

func NewServiceWithOptions(repo Repository, tokens *TokenManager, allowPasswordAuth bool, googleCfg GoogleConfig) *Service {
	googleCfg.normalize()
	return &Service{
		repo:              repo,
		tokens:            tokens,
		allowPasswordAuth: allowPasswordAuth,
		googleCfg:         googleCfg,
		httpClient:        &http.Client{Timeout: 20 * time.Second},
	}
}

func (s *Service) Register(ctx context.Context, email, password, displayName string) (AuthResult, error) {
	if !s.allowPasswordAuth {
		return AuthResult{}, ErrAuthDisabled
	}
	email = strings.ToLower(strings.TrimSpace(email))
	displayName = strings.TrimSpace(displayName)
	if _, err := mail.ParseAddress(email); err != nil {
		return AuthResult{}, fmt.Errorf("%w: invalid email address", ErrValidation)
	}
	if displayName == "" {
		return AuthResult{}, fmt.Errorf("%w: display_name is required", ErrValidation)
	}
	if err := ValidatePasswordStrength(password); err != nil {
		return AuthResult{}, fmt.Errorf("%w: %v", ErrValidation, err)
	}

	hash, err := HashPassword(password)
	if err != nil {
		return AuthResult{}, err
	}
	u, err := s.repo.CreateUser(ctx, email, hash, displayName)
	if err != nil {
		return AuthResult{}, err
	}
	return s.issueSession(ctx, u)
}

func (s *Service) Login(ctx context.Context, email, password string) (AuthResult, error) {
	if !s.allowPasswordAuth {
		return AuthResult{}, ErrAuthDisabled
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || password == "" {
		return AuthResult{}, ErrInvalidCreds
	}
	u, err := s.repo.GetUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, ErrUserNotFound) {
			return AuthResult{}, ErrInvalidCreds
		}
		return AuthResult{}, err
	}
	if u.AuthProvider != "local" || u.PasswordHash == "" || VerifyPassword(u.PasswordHash, password) != nil {
		return AuthResult{}, ErrInvalidCreds
	}
	return s.issueSession(ctx, u)
}

func (s *Service) Refresh(ctx context.Context, refreshToken string) (AuthResult, error) {
	if strings.TrimSpace(refreshToken) == "" {
		return AuthResult{}, ErrInvalidToken
	}
	hash := HashToken(refreshToken)
	rec, err := s.repo.ConsumeRefreshToken(ctx, hash)
	if err != nil {
		return AuthResult{}, ErrInvalidToken
	}
	u, err := s.repo.GetUserByID(ctx, rec.UserID)
	if err != nil {
		return AuthResult{}, err
	}
	famExp := time.Now().UTC().Add(30 * 24 * time.Hour)
	if rec.FamilyExpiresAt != nil {
		famExp = *rec.FamilyExpiresAt
	}
	return s.issueSessionWithFamily(ctx, u, rec.FamilyID, famExp)
}

func (s *Service) Logout(ctx context.Context, refreshToken string) error {
	if strings.TrimSpace(refreshToken) == "" {
		return nil
	}
	return s.repo.RevokeRefreshToken(ctx, HashToken(refreshToken))
}

func (s *Service) Me(ctx context.Context, userID string) (User, error) {
	return s.repo.GetUserByID(ctx, userID)
}

func (s *Service) UpdateProfile(ctx context.Context, userID string, displayName, avatarURL, username *string) (User, error) {
	var cleanName *string
	if displayName != nil {
		trimmed := strings.TrimSpace(*displayName)
		if trimmed == "" || utf8.RuneCountInString(trimmed) > 120 {
			return User{}, fmt.Errorf("%w: display_name must be 1..120 characters", ErrValidation)
		}
		cleanName = &trimmed
	}
	var cleanAvatar *string
	if avatarURL != nil {
		trimmed := strings.TrimSpace(*avatarURL)
		if !httputil.IsSafeURLOrText(trimmed, true) {
			return User{}, fmt.Errorf("%w: avatar_url must be an http(s) URL", ErrValidation)
		}
		cleanAvatar = &trimmed
	}
	var cleanUsername *string
	if username != nil {
		norm, err := NormalizeUsername(*username)
		if err != nil {
			return User{}, fmt.Errorf("%w: %s", ErrValidation, err.Error())
		}
		cleanUsername = &norm
	}
	return s.repo.UpdateProfile(ctx, userID, cleanName, cleanAvatar, cleanUsername)
}

func (s *Service) CheckUsernameAvailability(ctx context.Context, userID, rawUsername string) (string, bool, error) {
	norm, err := NormalizeUsername(rawUsername)
	if err != nil {
		return "", false, fmt.Errorf("%w: %s", ErrValidation, err.Error())
	}
	ok, err := s.repo.IsUsernameAvailable(ctx, userID, norm)
	return norm, ok, err
}

// DeleteAccount verifies explicit confirmation email matching the user's account and soft-deletes + anonymizes it.
func (s *Service) DeleteAccount(ctx context.Context, userID, confirmEmail string) error {
	trimmed := strings.TrimSpace(confirmEmail)
	if trimmed == "" {
		return fmt.Errorf("%w: confirm_email is required", ErrValidation)
	}
	u, err := s.repo.GetUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if !strings.EqualFold(u.Email, trimmed) {
		return fmt.Errorf("%w: confirmation email does not match your account", ErrValidation)
	}
	return s.repo.DeleteAccount(ctx, userID)
}

func (s *Service) IssueWSTicket(ctx context.Context, userID string) (string, error) {
	return s.repo.CreateEphemeralTicket(ctx, "ws", userID, 30*time.Second)
}

func (s *Service) issueSession(ctx context.Context, u User) (AuthResult, error) {
	return s.issueSessionWithFamily(ctx, u, uuid.NewString(), time.Now().UTC().Add(30*24*time.Hour))
}

func (s *Service) issueSessionWithFamily(ctx context.Context, u User, familyID string, familyExpiresAt time.Time) (AuthResult, error) {
	access, exp, err := s.tokens.IssueAccessToken(u)
	if err != nil {
		return AuthResult{}, err
	}
	plainRefresh, refreshHash, refreshExp, err := s.tokens.GenerateRefreshToken()
	if err != nil {
		return AuthResult{}, err
	}
	if err := s.repo.SaveRefreshToken(ctx, u.ID, refreshHash, familyID, refreshExp, familyExpiresAt); err != nil {
		return AuthResult{}, err
	}
	return AuthResult{
		AccessToken:  access,
		RefreshToken: plainRefresh,
		TokenType:    "Bearer",
		ExpiresAt:    exp,
		User:         u,
	}, nil
}
