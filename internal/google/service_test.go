package google

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/gin-gonic/gin"
)

type memGoogleRepo struct {
	mu         sync.Mutex
	conns      map[string]OAuthConnection
	links      []FileLink
	users      map[string]struct{ email, provider string }
	usedNonces map[string]bool
}

func newMemGoogleRepo() *memGoogleRepo {
	return &memGoogleRepo{
		conns:      make(map[string]OAuthConnection),
		users:      make(map[string]struct{ email, provider string }),
		usedNonces: make(map[string]bool),
	}
}

func (m *memGoogleRepo) UpsertOAuthConnection(_ context.Context, conn OAuthConnection) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.conns[conn.UserID] = conn
	return nil
}

func (m *memGoogleRepo) GetOAuthConnection(_ context.Context, userID string) (OAuthConnection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.conns[userID]
	if !ok {
		return OAuthConnection{}, ErrNotConnected
	}
	return c, nil
}

func (m *memGoogleRepo) DeleteOAuthConnection(_ context.Context, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.conns, userID)
	return nil
}

func (m *memGoogleRepo) UpsertFileLink(_ context.Context, link FileLink) (FileLink, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	link.ID = "link-1"
	m.links = append(m.links, link)
	return link, nil
}

func (m *memGoogleRepo) ListFileLinks(_ context.Context, workspaceID string) ([]FileLink, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []FileLink
	for _, l := range m.links {
		if l.WorkspaceID == workspaceID {
			out = append(out, l)
		}
	}
	return out, nil
}

func (m *memGoogleRepo) GetFileLink(_ context.Context, workspaceID, linkID string) (FileLink, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range m.links {
		if l.WorkspaceID == workspaceID && l.ID == linkID {
			return l, nil
		}
	}
	return FileLink{}, ErrFileNotFound
}

func (m *memGoogleRepo) DeleteFileLink(_ context.Context, workspaceID, linkID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, l := range m.links {
		if l.WorkspaceID == workspaceID && l.ID == linkID {
			m.links = append(m.links[:i], m.links[i+1:]...)
			return nil
		}
	}
	return ErrFileNotFound
}

func (m *memGoogleRepo) GetUserLoginIdentity(_ context.Context, userID string) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[userID]
	if !ok {
		return "", "", ErrNotConnected
	}
	return u.email, u.provider, nil
}

func (m *memGoogleRepo) ConsumeOAuthStateNonce(_ context.Context, nonceHash string, _ time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.usedNonces[nonceHash] {
		return false, nil
	}
	m.usedNonces[nonceHash] = true
	return true, nil
}

func TestParseGoogleFileRef(t *testing.T) {
	id, kind, err := ParseGoogleFileRef("https://docs.google.com/document/d/195j9eDD3ccgjQRttHhJPymLJUCOUjs-jmwTrekvdjFE/edit", "")
	if err != nil || id != "195j9eDD3ccgjQRttHhJPymLJUCOUjs-jmwTrekvdjFE" || kind != "doc" {
		t.Fatalf("unexpected parse result: %s %s %v", id, kind, err)
	}

	id, kind, err = ParseGoogleFileRef("https://docs.google.com/spreadsheets/d/1BxiMVs0XRA5nFMdKvBdBZjgmUUqptlbs74OgvE2upms/edit", "")
	if err != nil || kind != "sheet" {
		t.Fatalf("expected sheet, got %s %v", kind, err)
	}

	if _, _, err := ParseGoogleFileRef("invalid", "doc"); err == nil {
		t.Fatal("expected error for invalid short input")
	}
}

func TestEncryptDecryptAndOAuthCreateFileFlow(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	enc, err := encryptToken(key, "refresh-secret-value")
	if err != nil {
		t.Fatalf("encrypt failed: %v", err)
	}
	dec, err := decryptToken(key, enc)
	if err != nil || dec != "refresh-secret-value" {
		t.Fatalf("decrypt mismatch: %q %v", dec, err)
	}

	var sharedPayload map[string]any
	mockGoogle := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "mock-access",
				"refresh_token": "mock-refresh",
				"expires_in":    3600,
				"scope":         "openid email " + DriveFileScope,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/userinfo":
			_ = json.NewEncoder(w).Encode(map[string]any{"email": "user1@gmail.com"})
		case r.Method == http.MethodPost && r.URL.Path == "/drive/v3/files":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":          "doc-abc-123456",
				"name":        "Meeting Notes",
				"webViewLink": "https://docs.google.com/document/d/doc-abc-123456/edit",
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/drive/v3/files/doc-abc-123456/permissions"):
			_ = json.NewDecoder(r.Body).Decode(&sharedPayload)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "anyoneWithLink"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockGoogle.Close()

	repo := newMemGoogleRepo()
	repo.users["user-1"] = struct{ email, provider string }{email: "user1@gmail.com", provider: "google"}
	svc := NewService(ServiceConfig{
		ClientID:     "client-id",
		ClientSecret: "client-secret",
		RedirectURL:  "http://localhost:8080/api/v1/google/oauth/callback",
		StateSecret:  []byte("state-secret-key"),
		TokenEncKey:  key,
		AuthBaseURL:  mockGoogle.URL + "/auth",
		OAuthBaseURL: mockGoogle.URL,
		APIBaseURL:   mockGoogle.URL,
		UserInfoURL:  mockGoogle.URL + "/userinfo",
	}, repo)

	authURL, err := svc.BuildAuthURL("user-1")
	if err != nil {
		t.Fatalf("BuildAuthURL: %v", err)
	}
	u, _ := url.Parse(authURL)
	state := u.Query().Get("state")

	// Tampered state rejected
	if _, err := svc.HandleCallback(context.Background(), "code1", state+"tamper"); err == nil {
		t.Fatal("expected tampered state to fail")
	}

	userID, err := svc.HandleCallback(context.Background(), "code1", state)
	if err != nil || userID != "user-1" {
		t.Fatalf("HandleCallback failed: %v", err)
	}

	link, err := svc.CreateWorkspaceFile(context.Background(), "ws-1", "user-1", "Meeting Notes", "doc", "writer")
	if err != nil {
		t.Fatalf("CreateWorkspaceFile failed: %v", err)
	}
	if link.GoogleFileID != "doc-abc-123456" || !link.SharedAnyone || link.FileType != "doc" {
		t.Fatalf("unexpected file link: %+v", link)
	}
	if sharedPayload["type"] != "anyone" || sharedPayload["role"] != "writer" {
		t.Fatalf("expected type=anyone writer permission, got %+v", sharedPayload)
	}
}

func TestGoogleDriveOAuthSessionBindingAndFileDeleteRBAC(t *testing.T) {
	gin.SetMode(gin.TestMode)
	key := []byte("0123456789abcdef0123456789abcdef")
	connectedEmail := "attacker@gmail.com"
	mockGoogle := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "mock-access",
				"refresh_token": "mock-refresh",
				"expires_in":    3600,
				"scope":         "openid email " + DriveFileScope,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/userinfo":
			_ = json.NewEncoder(w).Encode(map[string]any{"email": connectedEmail})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockGoogle.Close()

	repo := newMemGoogleRepo()
	repo.users["user-attacker"] = struct{ email, provider string }{email: "attacker@gmail.com", provider: "google"}
	repo.users["user-owner"] = struct{ email, provider string }{email: "owner@gmail.com", provider: "google"}
	svc := NewService(ServiceConfig{
		ClientID:     "client-id",
		ClientSecret: "client-secret",
		RedirectURL:  "http://localhost:8080/auth/google/callback",
		StateSecret:  []byte("state-secret-key"),
		TokenEncKey:  key,
		AuthBaseURL:  mockGoogle.URL + "/auth",
		OAuthBaseURL: mockGoogle.URL,
		APIBaseURL:   mockGoogle.URL,
		UserInfoURL:  mockGoogle.URL + "/userinfo",
	}, repo)
	h := NewHandler(svc, nil, "")

	actorID := "user-attacker"
	actorRole := "member"
	r := gin.New()
	authMW := func(c *gin.Context) {
		c.Set(auth.ContextUserIDKey, actorID)
		c.Set("workspace_role", actorRole)
		c.Next()
	}
	h.RegisterRoutes(r.Group("/api/v1"), authMW)
	h.RegisterWorkspaceRoutes(r.Group("/api/v1/workspaces/:workspaceId", authMW))

	// BE-02: /google/oauth/start sets HttpOnly cookie and rejects missing cookie
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/google/oauth/start", nil))
	if w.Code != http.StatusFound {
		t.Fatalf("expected 302 from /google/oauth/start, got %d", w.Code)
	}
	var driveCookie *http.Cookie
	for _, ck := range w.Result().Cookies() {
		if ck.Name == oauthDriveCookieName {
			driveCookie = ck
		}
	}
	if driveCookie == nil || !driveCookie.HttpOnly {
		t.Fatalf("expected HttpOnly %s cookie", oauthDriveCookieName)
	}
	u, _ := url.Parse(w.Header().Get("Location"))
	state := u.Query().Get("state")

	// Missing cookie rejected
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/google/oauth/callback?code=c1&state="+url.QueryEscape(state), nil))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 without drive cookie, got %d", w.Code)
	}

	// Mismatched victim Google email rejected with 403 even via non-cookie /oauth/url flow
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/google/oauth/url", nil))
	var urlResp struct {
		Data struct {
			AuthURL string `json:"auth_url"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &urlResp)
	u2, _ := url.Parse(urlResp.Data.AuthURL)
	connectedEmail = "victim@gmail.com"
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/google/oauth/callback?code=c1&state="+url.QueryEscape(u2.Query().Get("state")), nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when Google Drive email mismatches Coora login email, got %d: %s", w.Code, w.Body.String())
	}

	// Matching email + valid cookie succeeds once, replay rejected
	connectedEmail = "attacker@gmail.com"
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/google/oauth/callback?code=c1&state="+url.QueryEscape(state), nil)
	req.AddCookie(driveCookie)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid cookie & matching email, got %d: %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/google/oauth/callback?code=c1&state="+url.QueryEscape(state), nil)
	req2.AddCookie(driveCookie)
	r.ServeHTTP(w, req2)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on state replay, got %d", w.Code)
	}

	// BE-07: Member cannot unlink a file uploaded by another user; uploader or owner can
	repo.links = append(repo.links, FileLink{ID: "link-owner", WorkspaceID: "ws-1", OwnerUserID: "user-owner"})
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/v1/workspaces/ws-1/google/files/link-owner", nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member deleting another user's file link, got %d", w.Code)
	}
	actorID = "user-owner"
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/v1/workspaces/ws-1/google/files/link-owner", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for uploader deleting own file link, got %d", w.Code)
	}
}
