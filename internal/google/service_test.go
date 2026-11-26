package google

import (
	"bytes"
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
	"github.com/google/uuid"
)

type memGoogleRepo struct {
	mu         sync.Mutex
	conns      map[string]OAuthConnection
	links      []FileLink
	users      map[string]struct{ email, provider string }
	usedNonces map[string]bool
	tickets    map[string]struct {
		userID string
		exp    time.Time
		used   bool
	}
}

func newMemGoogleRepo() *memGoogleRepo {
	return &memGoogleRepo{
		conns:      make(map[string]OAuthConnection),
		users:      make(map[string]struct{ email, provider string }),
		usedNonces: make(map[string]bool),
		tickets: make(map[string]struct {
			userID string
			exp    time.Time
			used   bool
		}),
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

func (m *memGoogleRepo) CreateOAuthTicket(_ context.Context, userID string, ttl time.Duration) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	tok := "tkt-" + uuid.NewString()
	m.tickets[tok] = struct {
		userID string
		exp    time.Time
		used   bool
	}{userID: userID, exp: time.Now().UTC().Add(ttl)}
	return tok, nil
}

func (m *memGoogleRepo) ConsumeOAuthTicket(_ context.Context, plainTicket string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tickets[plainTicket]
	if !ok || t.used || time.Now().UTC().After(t.exp) {
		return "", ErrInvalidTicket
	}
	t.used = true
	m.tickets[plainTicket] = t
	return t.userID, nil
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

	id, kind, err = ParseGoogleFileRef("https://docs.google.com/forms/d/1FAIpQLSeAbCdEfGhIjKlMnOpQrStUvWxYz123456/edit", "")
	if err != nil || kind != "form" || id != "1FAIpQLSeAbCdEfGhIjKlMnOpQrStUvWxYz123456" {
		t.Fatalf("expected form, got %s %s %v", id, kind, err)
	}

	id, kind, err = ParseGoogleFileRef("https://docs.google.com/forms/d/e/1FAIpQLPubFormXYZ123/viewform", "")
	if err != nil || kind != "form" || id != "e/1FAIpQLPubFormXYZ123" {
		t.Fatalf("expected published form, got %s %s %v", id, kind, err)
	}
	_, embedURL, previewURL := BuildGoogleFileURLs("form", id)
	if !strings.Contains(embedURL, "viewform?embedded=true") || embedURL != previewURL {
		t.Fatalf("unexpected published form URLs: %s %s", embedURL, previewURL)
	}

	id, kind, err = ParseGoogleFileRef("https://keep.google.com/u/0/#NOTE/note-id-123", "")
	if err != nil || kind != "note" || id != "keep:note-id-123" {
		t.Fatalf("expected keep note, got %s %s %v", id, kind, err)
	}

	id, kind, err = ParseGoogleFileRef("https://docs.google.com/document/d/195j9eDD3ccgjQRttHhJPymLJUCOUjs-jmwTrekvdjFE/edit", "note")
	if err != nil || kind != "note" {
		t.Fatalf("expected explicit note override on doc URL, got %s %v", kind, err)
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

	cookieSecret := "browser-cookie-secret-123"
	authURL, err := svc.BuildAuthURLWithBinding(context.Background(), "user-1", hashOpaque(cookieSecret))
	if err != nil {
		t.Fatalf("BuildAuthURLWithBinding: %v", err)
	}
	u, _ := url.Parse(authURL)
	state := u.Query().Get("state")

	// Tampered state rejected
	if _, err := svc.HandleCallbackWithBinding(context.Background(), "code1", state+"tamper", cookieSecret); err == nil {
		t.Fatal("expected tampered state to fail")
	}

	// Missing cookie rejected
	if _, err := svc.HandleCallbackWithBinding(context.Background(), "code1", state, ""); err == nil {
		t.Fatal("expected missing cookie to fail")
	}

	userID, err := svc.HandleCallbackWithBinding(context.Background(), "code1", state, cookieSecret)
	if err != nil || userID != "user-1" {
		t.Fatalf("HandleCallbackWithBinding failed: %v", err)
	}

	for _, kind := range []string{"doc", "form", "note"} {
		link, err := svc.CreateWorkspaceFile(context.Background(), "ws-1", "user-1", "Item "+kind, kind, "writer")
		if err != nil {
			t.Fatalf("CreateWorkspaceFile(%s) failed: %v", kind, err)
		}
		if link.GoogleFileID != "doc-abc-123456" || !link.SharedAnyone || link.FileType != kind {
			t.Fatalf("unexpected file link for %s: %+v", kind, link)
		}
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
	repo.users["user-attacker"] = struct{ email, provider string }{email: "attacker@gmail.com", provider: "local"}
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

	// Deprecated /google/oauth/url returns 410 Gone
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/google/oauth/url", nil))
	if w.Code != http.StatusGone {
		t.Fatalf("expected 410 from deprecated /google/oauth/url, got %d", w.Code)
	}

	// BE-02: POST /google/oauth/ticket -> browser-navigable GET /google/oauth/start?ticket=... sets HttpOnly cookie
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/google/oauth/ticket", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 from /google/oauth/ticket, got %d: %s", w.Code, w.Body.String())
	}
	var ticketResp struct {
		Data struct {
			Ticket   string `json:"ticket"`
			StartURL string `json:"start_url"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &ticketResp)

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, ticketResp.Data.StartURL, nil))
	if w.Code != http.StatusFound {
		t.Fatalf("expected 302 from /google/oauth/start?ticket=..., got %d: %s", w.Code, w.Body.String())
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

	// Mismatched victim Google email rejected with 403 (even when Coora user is local provider)
	connectedEmail = "victim@gmail.com"
	w = httptest.NewRecorder()
	reqMismatch := httptest.NewRequest(http.MethodGet, "/api/v1/google/oauth/callback?code=c1&state="+url.QueryEscape(state), nil)
	reqMismatch.AddCookie(driveCookie)
	r.ServeHTTP(w, reqMismatch)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when Google Drive email mismatches Coora login email, got %d: %s", w.Code, w.Body.String())
	}

	// Re-issue ticket+cookie since state nonce was consumed, then matching email + valid cookie succeeds once, replay rejected
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/google/oauth/ticket", nil))
	_ = json.Unmarshal(w.Body.Bytes(), &ticketResp)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, ticketResp.Data.StartURL, nil))
	for _, ck := range w.Result().Cookies() {
		if ck.Name == oauthDriveCookieName {
			driveCookie = ck
		}
	}
	u2, _ := url.Parse(w.Header().Get("Location"))
	state2 := u2.Query().Get("state")

	connectedEmail = "attacker@gmail.com"
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/google/oauth/callback?code=c1&state="+url.QueryEscape(state2), nil)
	req.AddCookie(driveCookie)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid cookie & matching email, got %d: %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/google/oauth/callback?code=c1&state="+url.QueryEscape(state2), nil)
	req2.AddCookie(driveCookie)
	r.ServeHTTP(w, req2)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on state replay, got %d", w.Code)
	}

	// BE-07 & UUID validation: invalid UUID rejected 400; member cannot unlink another user's file; uploader or owner can
	linkUUID := uuid.NewString()
	repo.links = append(repo.links, FileLink{ID: linkUUID, WorkspaceID: "ws-1", OwnerUserID: "user-owner"})
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/v1/workspaces/ws-1/google/files/not-a-uuid", nil))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid linkId UUID, got %d", w.Code)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/v1/workspaces/ws-1/google/files/"+linkUUID, nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member deleting another user's file link, got %d", w.Code)
	}
	actorID = "user-owner"
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/v1/workspaces/ws-1/google/files/"+linkUUID, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for uploader deleting own file link, got %d", w.Code)
	}

	// Google Form & Note link via POST /google/files/link
	w = httptest.NewRecorder()
	reqForm := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/ws-1/google/files/link", bytes.NewBufferString(`{"url_or_id":"https://docs.google.com/forms/d/1FormIDLongEnough12345/edit","title":"Survey"}`))
	reqForm.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, reqForm)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 linking google form, got %d: %s", w.Code, w.Body.String())
	}
	var formResp struct {
		Data FileLink `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &formResp)
	if formResp.Data.FileType != "form" || !strings.Contains(formResp.Data.EmbedURL, "viewform?embedded=true") {
		t.Fatalf("unexpected form embed metadata: %+v", formResp.Data)
	}
}
