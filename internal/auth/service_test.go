package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type memAuthRepo struct {
	mu         sync.Mutex
	users      map[string]User
	byEmail    map[string]string
	bySub      map[string]string
	tokens     map[string]RefreshTokenRecord
	codes      map[string]GoogleLoginCodeRecord
	usedNonces map[string]bool
	tickets    map[string]struct {
		purpose string
		userID  string
		exp     time.Time
		used    bool
	}
	soleOwnerUsers map[string]bool
}

func newMemAuthRepo() *memAuthRepo {
	return &memAuthRepo{
		users:      make(map[string]User),
		byEmail:    make(map[string]string),
		bySub:      make(map[string]string),
		tokens:     make(map[string]RefreshTokenRecord),
		codes:      make(map[string]GoogleLoginCodeRecord),
		usedNonces: make(map[string]bool),
		tickets: make(map[string]struct {
			purpose, userID string
			exp             time.Time
			used            bool
		}),
		soleOwnerUsers: make(map[string]bool),
	}
}

func (m *memAuthRepo) pickUniqueUsernameLocked(email, excludeID string) string {
	base := baseUsernameFromEmail(email)
	candidate := base
	for i := 1; i <= 50; i++ {
		if i > 1 {
			suffix := fmt.Sprintf("_%d", i)
			prefix := base
			if len(prefix) > 20-len(suffix) {
				prefix = prefix[:20-len(suffix)]
			}
			candidate = prefix + suffix
		}
		taken := false
		for id, u := range m.users {
			if u.DeletedAt == nil && id != excludeID && strings.EqualFold(u.Username, candidate) {
				taken = true
				break
			}
		}
		if !taken {
			return candidate
		}
	}
	return base
}

func (m *memAuthRepo) CreateUser(_ context.Context, email, passwordHash, displayName string) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.byEmail[email]; exists {
		return User{}, ErrEmailTaken
	}
	now := time.Now().UTC()
	id := uuid.NewString()
	u := User{
		ID:           id,
		Email:        email,
		PasswordHash: passwordHash,
		AuthProvider: "local",
		Username:     m.pickUniqueUsernameLocked(email, id),
		DisplayName:  displayName,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	m.users[u.ID] = u
	m.byEmail[email] = u.ID
	return u, nil
}

func (m *memAuthRepo) UpsertGoogleUser(_ context.Context, googleSub, email, displayName, avatarURL string) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	email = strings.ToLower(strings.TrimSpace(email))
	if id, ok := m.bySub[googleSub]; ok {
		return m.users[id], nil
	}
	if id, ok := m.byEmail[email]; ok {
		u := m.users[id]
		wasNoSub := u.GoogleSub == nil || *u.GoogleSub == ""
		sub := googleSub
		u.GoogleSub = &sub
		u.AuthProvider = "google"
		u.PasswordHash = ""
		if u.Username == "" {
			u.Username = m.pickUniqueUsernameLocked(email, id)
		}
		m.users[id] = u
		m.bySub[googleSub] = id
		if wasNoSub {
			now := time.Now().UTC()
			for k, rec := range m.tokens {
				if rec.UserID == id && rec.RevokedAt == nil {
					rec.RevokedAt = &now
					m.tokens[k] = rec
				}
			}
		}
		return u, nil
	}
	now := time.Now().UTC()
	sub := googleSub
	id := uuid.NewString()
	u := User{
		ID:           id,
		Email:        email,
		GoogleSub:    &sub,
		AuthProvider: "google",
		Username:     m.pickUniqueUsernameLocked(email, id),
		DisplayName:  displayName,
		AvatarURL:    avatarURL,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	m.users[u.ID] = u
	m.byEmail[email] = u.ID
	m.bySub[googleSub] = u.ID
	return u, nil
}

func (m *memAuthRepo) GetUserByEmail(_ context.Context, email string) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.byEmail[email]
	if !ok {
		return User{}, ErrUserNotFound
	}
	u := m.users[id]
	if u.DeletedAt != nil {
		return User{}, ErrUserNotFound
	}
	return u, nil
}

func (m *memAuthRepo) GetUserByID(_ context.Context, id string) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok || u.DeletedAt != nil {
		return User{}, ErrUserNotFound
	}
	return u, nil
}

func (m *memAuthRepo) IsUsernameAvailable(_ context.Context, excludeUserID, username string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for uid, u := range m.users {
		if u.DeletedAt == nil && uid != excludeUserID && strings.EqualFold(u.Username, username) {
			return false, nil
		}
	}
	return true, nil
}

func (m *memAuthRepo) UpdateProfile(_ context.Context, id string, displayName, avatarURL, username *string) (User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok || u.DeletedAt != nil {
		return User{}, ErrUserNotFound
	}
	if displayName != nil && strings.TrimSpace(*displayName) != "" {
		u.DisplayName = strings.TrimSpace(*displayName)
	}
	if avatarURL != nil {
		u.AvatarURL = strings.TrimSpace(*avatarURL)
	}
	if username != nil {
		cleanUser := strings.ToLower(strings.TrimSpace(*username))
		if !strings.EqualFold(cleanUser, u.Username) {
			for otherID, other := range m.users {
				if other.DeletedAt == nil && otherID != id && strings.EqualFold(other.Username, cleanUser) {
					return User{}, ErrUsernameTaken
				}
			}
			now := time.Now().UTC()
			u.Username = cleanUser
			u.UsernameChangedAt = &now
		}
	}
	u.UpdatedAt = time.Now().UTC()
	m.users[id] = u
	return u, nil
}

func (m *memAuthRepo) DeleteAccount(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok || u.DeletedAt != nil {
		return ErrUserNotFound
	}
	if m.soleOwnerUsers[id] {
		return ErrLastOwner
	}
	now := time.Now().UTC()
	delete(m.byEmail, strings.ToLower(strings.TrimSpace(u.Email)))
	if u.GoogleSub != nil {
		delete(m.bySub, *u.GoogleSub)
	}
	u.DeletedAt = &now
	u.Email = "deleted-" + id + "@deleted.coora.invalid"
	u.GoogleSub = nil
	u.Username = ""
	u.UsernameChangedAt = nil
	u.PasswordHash = ""
	u.AuthProvider = "deleted"
	u.DisplayName = "Akun Dihapus"
	u.AvatarURL = ""
	m.users[id] = u
	for k, rec := range m.tokens {
		if rec.UserID == id && rec.RevokedAt == nil {
			rec.RevokedAt = &now
			m.tokens[k] = rec
		}
	}
	return nil
}

func (m *memAuthRepo) SaveRefreshToken(_ context.Context, userID, tokenHash, familyID string, expiresAt, familyExpiresAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	fExp := familyExpiresAt
	m.tokens[tokenHash] = RefreshTokenRecord{
		ID:              uuid.NewString(),
		UserID:          userID,
		TokenHash:       tokenHash,
		FamilyID:        familyID,
		ExpiresAt:       expiresAt,
		FamilyExpiresAt: &fExp,
		CreatedAt:       time.Now().UTC(),
	}
	return nil
}

func (m *memAuthRepo) ConsumeRefreshToken(_ context.Context, tokenHash string) (RefreshTokenRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.tokens[tokenHash]
	if !ok {
		return RefreshTokenRecord{}, ErrInvalidToken
	}
	now := time.Now().UTC()
	if rec.RevokedAt != nil {
		for k, other := range m.tokens {
			if other.FamilyID == rec.FamilyID && other.RevokedAt == nil {
				other.RevokedAt = &now
				m.tokens[k] = other
			}
		}
		return RefreshTokenRecord{}, ErrInvalidToken
	}
	if now.After(rec.ExpiresAt) || (rec.FamilyExpiresAt != nil && now.After(*rec.FamilyExpiresAt)) {
		return RefreshTokenRecord{}, ErrInvalidToken
	}
	rec.RevokedAt = &now
	m.tokens[tokenHash] = rec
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

func (m *memAuthRepo) SaveGoogleLoginCode(_ context.Context, userID, codeHash, codeChallenge string, expiresAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.codes[codeHash] = GoogleLoginCodeRecord{
		ID:            uuid.NewString(),
		CodeHash:      codeHash,
		UserID:        userID,
		CodeChallenge: codeChallenge,
		ExpiresAt:     expiresAt,
		CreatedAt:     time.Now().UTC(),
	}
	return nil
}

func (m *memAuthRepo) ConsumeGoogleLoginCode(_ context.Context, codeHash string) (User, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.codes[codeHash]
	if !ok || rec.UsedAt != nil || time.Now().UTC().After(rec.ExpiresAt) {
		return User{}, "", ErrInvalidToken
	}
	now := time.Now().UTC()
	rec.UsedAt = &now
	m.codes[codeHash] = rec
	return m.users[rec.UserID], rec.CodeChallenge, nil
}

func (m *memAuthRepo) CreateEphemeralTicket(_ context.Context, purpose, userID string, ttl time.Duration) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	plain := base64.RawURLEncoding.EncodeToString(buf)
	m.tickets[HashToken(plain)] = struct {
		purpose string
		userID  string
		exp     time.Time
		used    bool
	}{purpose: purpose, userID: userID, exp: time.Now().UTC().Add(ttl)}
	return plain, nil
}

func (m *memAuthRepo) ConsumeEphemeralTicket(_ context.Context, purpose, plainTicket string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	h := HashToken(strings.TrimSpace(plainTicket))
	t, ok := m.tickets[h]
	if !ok || t.purpose != purpose || t.used || time.Now().UTC().After(t.exp) {
		return "", ErrInvalidToken
	}
	t.used = true
	m.tickets[h] = t
	return t.userID, nil
}

func (m *memAuthRepo) ConsumeOAuthStateNonce(_ context.Context, nonceHash string, _ time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.usedNonces[nonceHash] {
		return false, nil
	}
	m.usedNonces[nonceHash] = true
	return true, nil
}

func (m *memAuthRepo) IsUserActive(_ context.Context, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	return ok && u.DeletedAt == nil, nil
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

func TestGoogleLoginFlowsAndPasswordDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockGoogle := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "mock-access",
				"id_token":     "valid-id-token",
			})
		case "/tokeninfo":
			tok := r.URL.Query().Get("id_token")
			if tok != "valid-id-token" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"iss":            "https://accounts.google.com",
				"sub":            "google-sub-123",
				"aud":            "google-client-id",
				"email":          "student@univ.ac.id",
				"email_verified": "true",
				"name":           "Student A",
				"picture":        "https://example.com/pic.png",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockGoogle.Close()

	repo := newMemAuthRepo()
	tm := NewTokenManager("test-secret-key-at-least-32-chars!!", 15*time.Minute, 24*time.Hour)
	svc := NewServiceWithOptions(repo, tm, false, GoogleConfig{
		ClientID:        "google-client-id",
		ClientSecret:    "google-client-secret",
		RedirectURL:     "http://localhost:8080/auth/google/callback",
		StateSecret:     []byte("state-secret-key"),
		SuccessRedirect: "http://localhost:3000/auth/callback",
		AllowedOrigins:  []string{"http://localhost:3000"},
		AuthBaseURL:     mockGoogle.URL + "/auth",
		TokenURL:        mockGoogle.URL + "/token",
		TokenInfoURL:    mockGoogle.URL + "/tokeninfo",
	})
	h := NewHandler(svc)

	r := gin.New()
	r.Use(httputil.RequestIDMiddleware())
	api := r.Group("/api/v1")
	h.RegisterRoutes(api, RequireAuth(tm))

	// 1. Password register/login blocked with 403 when AllowPasswordAuth=false
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", bytes.NewBufferString(`{"email":"a@b.com","password":"password123","display_name":"A"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when password auth disabled, got %d", w.Code)
	}

	// 2. Direct ID token login -> 200 and creates Google user
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/google", bytes.NewBufferString(`{"id_token":"valid-id-token"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 google id_token login, got %d: %s", w.Code, w.Body.String())
	}
	var idResp struct {
		Data AuthResult `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &idResp)
	if idResp.Data.User.Email != "student@univ.ac.id" || idResp.Data.User.AuthProvider != "google" || idResp.Data.AccessToken == "" {
		t.Fatalf("unexpected google user response: %+v", idResp.Data)
	}

	// Invalid ID token -> 401
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/google", bytes.NewBufferString(`{"id_token":"bad-token"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad google token, got %d", w.Code)
	}

	// 3. Deprecated /auth/google/url disabled (410); /auth/google/start sets cookie + PKCE S256 + code exchange
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/google/url?redirect_to=https://evil.example.com", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusGone {
		t.Fatalf("expected 410 for deprecated /auth/google/url, got %d", w.Code)
	}

	verifier := "pkce-verifier-string-minimum-43-characters-long-12345"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/google/start?redirect_to=https://evil.example.com&code_challenge_method=S256&code_challenge="+challenge, nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		t.Fatalf("expected 302 /auth/google/start, got %d: %s", w.Code, w.Body.String())
	}
	var startCookie *http.Cookie
	for _, ck := range w.Result().Cookies() {
		if ck.Name == oauthLoginCookieName {
			startCookie = ck
		}
	}
	if startCookie == nil {
		t.Fatal("expected login binding cookie from /auth/google/start")
	}
	parsedAuth, _ := url.Parse(w.Header().Get("Location"))
	state := parsedAuth.Query().Get("state")

	if !IsGoogleLoginState([]byte("state-secret-key"), state) {
		t.Fatal("expected IsGoogleLoginState to return true for login state")
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/google/callback?code=oauth-code-1&state="+url.QueryEscape(state), nil)
	req.AddCookie(startCookie)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		t.Fatalf("expected 302 redirect from callback, got %d: %s", w.Code, w.Body.String())
	}
	loc := w.Header().Get("Location")
	// Open redirect to evil.example.com must have been sanitized back to http://localhost:3000/auth/callback
	if !strings.HasPrefix(loc, "http://localhost:3000/auth/callback?code=") {
		t.Fatalf("unexpected redirect location: %s", loc)
	}
	locURL, _ := url.Parse(loc)
	oneTimeCode := locURL.Query().Get("code")

	exBody, _ := json.Marshal(map[string]string{"code": oneTimeCode, "code_verifier": verifier})
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/google/exchange", bytes.NewReader(exBody))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 exchange, got %d: %s", w.Code, w.Body.String())
	}

	// Reusing single-use code -> 401
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/google/exchange", bytes.NewReader(exBody))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on reused code, got %d", w.Code)
	}
}

func TestDeleteAccountAndSoleOwnerGuard(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newMemAuthRepo()
	tm := NewTokenManager("test-secret-key-32bytes-minimum!", 15*time.Minute, 24*time.Hour)
	svc := NewService(repo, tm)
	h := NewHandler(svc)

	r := gin.New()
	api := r.Group("/api/v1")
	h.RegisterRoutes(api, RequireAuth(tm))

	// Register user A (normal delete) and user B (sole owner blocked)
	resA, err := svc.Register(context.Background(), "delete-me@example.com", "StrongPass123!", "User A")
	if err != nil {
		t.Fatalf("register A: %v", err)
	}
	resB, err := svc.Register(context.Background(), "owner@example.com", "StrongPass123!", "Owner B")
	if err != nil {
		t.Fatalf("register B: %v", err)
	}
	repo.soleOwnerUsers[resB.User.ID] = true

	// Empty body DELETE /api/v1/auth/me blocked -> 400 (confirm_email required)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+resA.AccessToken)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty-body delete account, got %d: %s", w.Code, w.Body.String())
	}

	// Sole owner blocked -> 409 Conflict
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/auth/me", bytes.NewBufferString(`{"confirm_email":"owner@example.com"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+resB.AccessToken)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for sole owner delete, got %d: %s", w.Code, w.Body.String())
	}

	// Confirmation email mismatch -> 400 Bad Request
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/auth/me", bytes.NewBufferString(`{"email":"wrong@example.com"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+resA.AccessToken)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on mismatched confirm email, got %d: %s", w.Code, w.Body.String())
	}

	// Valid confirmed DELETE /api/v1/auth/me -> 200 deleted:true
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/auth/me", bytes.NewBufferString(`{"confirm_email":"delete-me@example.com"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+resA.AccessToken)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"deleted":true`) {
		t.Fatalf("expected 200 deleted:true, got %d: %s", w.Code, w.Body.String())
	}

	// /me and /refresh fail after deletion
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+resA.AccessToken)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on /me after account deletion, got %d", w.Code)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", bytes.NewBufferString(`{"refresh_token":"`+resA.RefreshToken+`"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 refreshing revoked token of deleted account, got %d", w.Code)
	}

	// Same email can register fresh again after deletion
	if _, err := svc.Register(context.Background(), "delete-me@example.com", "StrongPass123!", "User A Rejoined"); err != nil {
		t.Fatalf("expected deleted email to be reusable for fresh signup, got %v", err)
	}
}

func TestSecurityRegressionAuthHardening(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockGoogle := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "mock-access",
				"id_token":     "valid-id-token",
			})
		case "/tokeninfo":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"iss":            "https://accounts.google.com",
				"sub":            "victim-google-sub",
				"aud":            "google-client-id",
				"email":          "victim@gmail.com",
				"email_verified": true,
				"name":           "Victim",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockGoogle.Close()

	repo := newMemAuthRepo()
	tm := NewTokenManager("test-secret-key-32bytes-minimum!", 15*time.Minute, 24*time.Hour)
	svc := NewServiceWithOptions(repo, tm, true, GoogleConfig{
		ClientID:        "google-client-id",
		ClientSecret:    "google-client-secret",
		RedirectURL:     "http://localhost:8080/auth/google/callback",
		StateSecret:     []byte("state-secret-key"),
		SuccessRedirect: "http://localhost:3000/auth/callback",
		AllowedOrigins:  []string{"http://localhost:3000"},
		AuthBaseURL:     mockGoogle.URL + "/auth",
		TokenURL:        mockGoogle.URL + "/token",
		TokenInfoURL:    mockGoogle.URL + "/tokeninfo",
	})
	h := NewHandler(svc)
	activeAuth := NewActiveAuth(tm, repo)
	h.SetPostDeleteHook(activeAuth.Invalidate)

	r := gin.New()
	h.RegisterRoutes(r.Group("/api/v1"), activeAuth.RequireAuth())

	// BE-09: >72 byte password returns 400 validation_error, not 500
	longPw := strings.Repeat("a", 80)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", bytes.NewBufferString(`{"email":"long@example.com","password":"`+longPw+`","display_name":"Long"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for >72 byte password, got %d: %s", w.Code, w.Body.String())
	}

	// BE-01: Pre-account takeover mitigated when victim logs in with Google
	attackerRes, err := svc.Register(context.Background(), "victim@gmail.com", "AttackerPass123!", "Attacker")
	if err != nil {
		t.Fatalf("attacker pre-register: %v", err)
	}
	if _, err := svc.LoginWithGoogleIDToken(context.Background(), "valid-id-token"); err != nil {
		t.Fatalf("victim google login: %v", err)
	}
	// Password login and old attacker refresh token must now both fail
	if _, err := svc.Login(context.Background(), "victim@gmail.com", "AttackerPass123!"); err == nil {
		t.Fatal("expected password login to be disabled after Google merge")
	}
	if _, err := svc.Refresh(context.Background(), attackerRes.RefreshToken); err == nil {
		t.Fatal("expected pre-merge refresh token to be revoked after Google login")
	}

	// BE-05: /auth/google/start sets cookie binding; missing cookie rejected, replay rejected
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/auth/google/start", nil))
	if w.Code != http.StatusFound {
		t.Fatalf("expected 302 from /auth/google/start, got %d", w.Code)
	}
	cookies := w.Result().Cookies()
	var loginCookie *http.Cookie
	for _, ck := range cookies {
		if ck.Name == oauthLoginCookieName {
			loginCookie = ck
		}
	}
	if loginCookie == nil || !loginCookie.HttpOnly {
		t.Fatalf("expected HttpOnly %s cookie", oauthLoginCookieName)
	}
	u, _ := url.Parse(w.Header().Get("Location"))
	state := u.Query().Get("state")

	// Callback without cookie -> 400 (Login CSRF blocked)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/auth/google/callback?code=c1&state="+url.QueryEscape(state), nil))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when login cookie is missing, got %d", w.Code)
	}

	// Callback with matching cookie -> 302 redirect, second replay -> 400
	w = httptest.NewRecorder()
	cbReq := httptest.NewRequest(http.MethodGet, "/api/v1/auth/google/callback?code=c1&state="+url.QueryEscape(state), nil)
	cbReq.AddCookie(loginCookie)
	r.ServeHTTP(w, cbReq)
	if w.Code != http.StatusFound {
		t.Fatalf("expected 302 with matching login cookie, got %d: %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	cbReq2 := httptest.NewRequest(http.MethodGet, "/api/v1/auth/google/callback?code=c1&state="+url.QueryEscape(state), nil)
	cbReq2.AddCookie(loginCookie)
	r.ServeHTTP(w, cbReq2)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 replaying single-use OAuth state, got %d", w.Code)
	}

	// Hardening: control-char obfuscated avatar_url rejected, and updating display_name preserves avatar_url (PP)
	victimRes, err := svc.LoginWithGoogleIDToken(context.Background(), "valid-id-token")
	if err != nil {
		t.Fatalf("victim login: %v", err)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/auth/me", bytes.NewBufferString("{\"avatar_url\":\"java\\tscript:alert(1)\"}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+victimRes.AccessToken)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for obfuscated javascript: avatar_url, got %d", w.Code)
	}

	// Set PP then update only display_name -> avatar_url MUST remain intact!
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/auth/me", bytes.NewBufferString(`{"avatar_url":"https://cdn.example.com/pp.png"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+victimRes.AccessToken)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 setting avatar_url, got %d: %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/auth/me", bytes.NewBufferString(`{"display_name":"Custom Name"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+victimRes.AccessToken)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 updating display_name, got %d: %s", w.Code, w.Body.String())
	}
	var profResp struct {
		Data User `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &profResp)
	if profResp.Data.AvatarURL != "https://cdn.example.com/pp.png" || profResp.Data.DisplayName != "Custom Name" {
		t.Fatalf("expected PP & display_name preserved, got %+v", profResp.Data)
	}

	// Refresh token race: parallel refresh with identical token allows only 1 winner + replay revokes family
	var wins atomic.Int32
	var newestRefresh string
	var rmu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, rErr := svc.Refresh(context.Background(), victimRes.RefreshToken)
			if rErr == nil {
				wins.Add(1)
				rmu.Lock()
				newestRefresh = res.RefreshToken
				rmu.Unlock()
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("expected exactly 1 concurrent refresh winner, got %d", wins.Load())
	}
	// Replay of already-consumed token revokes even newestRefresh in same family
	if _, rErr := svc.Refresh(context.Background(), victimRes.RefreshToken); rErr == nil {
		t.Fatal("expected replayed refresh token to fail")
	}
	if _, rErr := svc.Refresh(context.Background(), newestRefresh); rErr == nil {
		t.Fatal("expected refresh family to be revoked after replay detection")
	}

	// Ephemeral WS ticket works with ActiveAuth and is single-use
	activeAuth.SetTicketStore(repo)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/ws-ticket", nil)
	req.Header.Set("Authorization", "Bearer "+victimRes.AccessToken)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 /auth/ws-ticket, got %d: %s", w.Code, w.Body.String())
	}
	var tickResp struct {
		Data struct {
			Ticket string `json:"ticket"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &tickResp)
	if uid, tErr := repo.ConsumeEphemeralTicket(context.Background(), "ws", tickResp.Data.Ticket); tErr != nil || uid != victimRes.User.ID {
		t.Fatalf("expected valid ws ticket for %s, got uid=%s err=%v", victimRes.User.ID, uid, tErr)
	}
	if _, tErr := repo.ConsumeEphemeralTicket(context.Background(), "ws", tickResp.Data.Ticket); tErr == nil {
		t.Fatal("expected ws ticket to be single-use")
	}

	// BE-03: Deleted user's existing JWT is rejected immediately by ActiveAuth middleware
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/auth/me", bytes.NewBufferString(`{"confirm_email":"victim@gmail.com"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+victimRes.AccessToken)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 delete account, got %d: %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+victimRes.AccessToken)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on existing JWT immediately after account deletion, got %d", w.Code)
	}
}

func TestUsernamePersistenceValidationUniquenessAndAvailability(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newMemAuthRepo()
	tm := NewTokenManager("test-secret-key-32bytes-minimum!", 15*time.Minute, 24*time.Hour)
	svc := NewService(repo, tm)
	h := NewHandler(svc)

	r := gin.New()
	api := r.Group("/api/v1")
	h.RegisterRoutes(api, RequireAuth(tm))

	u1, err := repo.UpsertGoogleUser(context.Background(), "sub-u1", "budi@gmail.com", "Budi", "")
	if err != nil {
		t.Fatalf("UpsertGoogleUser u1: %v", err)
	}
	u2, err := repo.UpsertGoogleUser(context.Background(), "sub-u2", "budi@yahoo.com", "Budi Dua", "")
	if err != nil {
		t.Fatalf("UpsertGoogleUser u2: %v", err)
	}
	if u1.Username != "budi" || u2.Username == "" || u2.Username == u1.Username {
		t.Fatalf("expected unique auto-seeded usernames, got u1=%q u2=%q", u1.Username, u2.Username)
	}

	tok1, _, _ := tm.IssueAccessToken(u1)
	tok2, _, _ := tm.IssueAccessToken(u2)

	// Invalid username format -> 400
	for _, bad := range []string{"ab", "invalid user!", "thisusernameiswaytoolongforlimit"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/auth/me", bytes.NewBufferString(`{"username":"`+bad+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok1)
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for bad username %q, got %d: %s", bad, w.Code, w.Body.String())
		}
	}

	// Update username with @ prefix & uppercase -> normalized, persisted, username_changed_at set
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/auth/me", bytes.NewBufferString(`{"username":"@Budi.Dev_99"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok1)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 updating username, got %d: %s", w.Code, w.Body.String())
	}
	var upd struct {
		Data User `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &upd)
	if upd.Data.Username != "budi.dev_99" || upd.Data.UsernameChangedAt == nil || upd.Data.DisplayName != "Budi" {
		t.Fatalf("unexpected updated user: %+v", upd.Data)
	}

	// Another user attempting same username -> 409 username_taken
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/auth/me", bytes.NewBufferString(`{"username":"budi.dev_99"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok2)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "username_taken") {
		t.Fatalf("expected 409 username_taken for u2, got %d: %s", w.Code, w.Body.String())
	}

	// Check availability endpoint
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/username/check?username=@Budi.Dev_99", nil)
	req.Header.Set("Authorization", "Bearer "+tok2)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"available":false`) {
		t.Fatalf("expected available=false for u2, got %d: %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/username/check?username=fresh_handle", nil)
	req.Header.Set("Authorization", "Bearer "+tok2)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"available":true`) {
		t.Fatalf("expected available=true for fresh_handle, got %d: %s", w.Code, w.Body.String())
	}
}
