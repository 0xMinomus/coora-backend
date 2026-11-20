package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type memAuthRepo struct {
	mu      sync.Mutex
	users   map[string]User
	byEmail map[string]string
	tokens  map[string]RefreshTokenRecord
}

func newMemAuthRepo() *memAuthRepo {
	return &memAuthRepo{
		users:   make(map[string]User),
		byEmail: make(map[string]string),
		tokens:  make(map[string]RefreshTokenRecord),
	}
}

func (m *memAuthRepo) CreateUser(_ context.Context, email, passwordHash, displayName string) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.byEmail[email]; exists {
		return User{}, ErrEmailTaken
	}
	now := time.Now().UTC()
	u := User{
		ID:           uuid.NewString(),
		Email:        email,
		PasswordHash: passwordHash,
		DisplayName:  displayName,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	m.users[u.ID] = u
	m.byEmail[email] = u.ID
	return u, nil
}

func (m *memAuthRepo) GetUserByEmail(_ context.Context, email string) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.byEmail[email]
	if !ok {
		return User{}, ErrUserNotFound
	}
	return m.users[id], nil
}

func (m *memAuthRepo) GetUserByID(_ context.Context, id string) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return User{}, ErrUserNotFound
	}
	return u, nil
}

func (m *memAuthRepo) UpdateProfile(_ context.Context, id, displayName, avatarURL string) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return User{}, ErrUserNotFound
	}
	if displayName != "" {
		u.DisplayName = displayName
	}
	u.AvatarURL = avatarURL
	u.UpdatedAt = time.Now().UTC()
	m.users[id] = u
	return u, nil
}

func (m *memAuthRepo) SaveRefreshToken(_ context.Context, userID, tokenHash string, expiresAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tokens[tokenHash] = RefreshTokenRecord{
		ID:        uuid.NewString(),
		UserID:    userID,
		TokenHash: tokenHash,
		ExpiresAt: expiresAt,
		CreatedAt: time.Now().UTC(),
	}
	return nil
}

func (m *memAuthRepo) GetRefreshToken(_ context.Context, tokenHash string) (RefreshTokenRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.tokens[tokenHash]
	if !ok {
		return RefreshTokenRecord{}, ErrInvalidToken
	}
	return rec, nil
}

func (m *memAuthRepo) RevokeRefreshToken(_ context.Context, tokenHash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rec, ok := m.tokens[tokenHash]; ok && rec.RevokedAt == nil {
		now := time.Now().UTC()
		rec.RevokedAt = &now
		m.tokens[tokenHash] = rec
	}
	return nil
}

func TestAuthLifecycleAndHandlers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newMemAuthRepo()
	tm := NewTokenManager("test-secret-key-at-least-32-chars!!", 15*time.Minute, 24*time.Hour)
	svc := NewService(repo, tm)
	h := NewHandler(svc)

	r := gin.New()
	r.Use(httputil.RequestIDMiddleware())
	api := r.Group("/api/v1")
	h.RegisterRoutes(api, RequireAuth(tm))

	// 1. Register
	regBody := `{"email":"art@example.com","password":"supersecret123","display_name":"Art"}`
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", bytes.NewBufferString(regBody))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 register, got %d: %s", w.Code, w.Body.String())
	}

	var regResp struct {
		Data AuthResult `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &regResp); err != nil {
		t.Fatalf("decode register: %v", err)
	}
	if regResp.Data.AccessToken == "" || regResp.Data.RefreshToken == "" {
		t.Fatal("expected non-empty access and refresh tokens")
	}

	// 2. Duplicate register -> 409
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", bytes.NewBufferString(regBody))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 duplicate email, got %d", w.Code)
	}

	// 3. Unauthorized /me -> 401
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", w.Code)
	}

	// 4. Authorized /me -> 200
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+regResp.Data.AccessToken)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 /me, got %d: %s", w.Code, w.Body.String())
	}

	// 5. Refresh rotates refresh token; reusing old refresh token fails with 401
	refreshPayload, _ := json.Marshal(map[string]string{"refresh_token": regResp.Data.RefreshToken})
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", bytes.NewReader(refreshPayload))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 refresh, got %d: %s", w.Code, w.Body.String())
	}
	var refResp struct {
		Data AuthResult `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &refResp)
	if refResp.Data.RefreshToken == "" || refResp.Data.RefreshToken == regResp.Data.RefreshToken {
		t.Fatal("expected rotated refresh token")
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", bytes.NewReader(refreshPayload))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on reused refresh token, got %d", w.Code)
	}

	// 6. Wrong password login -> 401
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"email":"art@example.com","password":"wrong"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong password, got %d", w.Code)
	}

	// 7. Correct login -> 200
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"email":"art@example.com","password":"supersecret123"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 login, got %d", w.Code)
	}
}
