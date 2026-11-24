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
)

type memGoogleRepo struct {
	mu      sync.Mutex
	conns   map[string]OAuthConnection
	links   []FileLink
	members map[string][]MemberShareTarget
}

func newMemGoogleRepo() *memGoogleRepo {
	return &memGoogleRepo{
		conns:   make(map[string]OAuthConnection),
		members: make(map[string][]MemberShareTarget),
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

func (m *memGoogleRepo) DeleteFileLink(_ context.Context, _, _ string) error { return nil }

func (m *memGoogleRepo) ListWorkspaceMemberEmails(_ context.Context, workspaceID string) ([]MemberShareTarget, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]MemberShareTarget(nil), m.members[workspaceID]...), nil
}

func (m *memGoogleRepo) GetUserShareEmails(_ context.Context, userID string) (MemberShareTarget, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, list := range m.members {
		for _, item := range list {
			if item.UserID == userID {
				return item, nil
			}
		}
	}
	return MemberShareTarget{UserID: userID}, nil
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

	var sharedPayloads []map[string]any
	var sharedQueries []string
	mockGoogle := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "mock-access",
				"refresh_token": "mock-refresh",
				"expires_in":    3600,
				"scope":         "openid email " + DriveFileScope,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/drive/v3/files":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":          "doc-abc-123456",
				"name":        "Meeting Notes",
				"webViewLink": "https://docs.google.com/document/d/doc-abc-123456/edit",
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/drive/v3/files/doc-abc-123456/permissions"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			sharedPayloads = append(sharedPayloads, body)
			sharedQueries = append(sharedQueries, r.URL.RawQuery)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "userPerm"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockGoogle.Close()

	repo := newMemGoogleRepo()
	repo.members["ws-1"] = []MemberShareTarget{
		{UserID: "user-1", UserEmail: "owner@gmail.com"},
		{UserID: "user-2", UserEmail: "teammate@gmail.com"},
		{UserID: "user-3", UserEmail: "localuser@coora.invalid"},
	}
	svc := NewService(ServiceConfig{
		ClientID:     "client-id",
		ClientSecret: "client-secret",
		RedirectURL:  "http://localhost:8080/api/v1/google/oauth/callback",
		StateSecret:  []byte("state-secret-key"),
		TokenEncKey:  key,
		AuthBaseURL:  mockGoogle.URL + "/auth",
		OAuthBaseURL: mockGoogle.URL,
		APIBaseURL:   mockGoogle.URL,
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
	if link.GoogleFileID != "doc-abc-123456" || link.SharedAnyone || link.FileType != "doc" {
		t.Fatalf("unexpected file link: %+v", link)
	}
	if len(sharedPayloads) != 1 {
		t.Fatalf("expected 1 member share call (excluding creator & @coora.invalid), got %d: %+v", len(sharedPayloads), sharedPayloads)
	}
	if sharedPayloads[0]["type"] != "user" || sharedPayloads[0]["role"] != "writer" || sharedPayloads[0]["emailAddress"] != "teammate@gmail.com" {
		t.Fatalf("unexpected permission payload: %+v", sharedPayloads[0])
	}
	if !strings.Contains(sharedQueries[0], "sendNotificationEmail=false") {
		t.Fatalf("expected sendNotificationEmail=false query, got %q", sharedQueries[0])
	}

	// Newly joined member receives Drive user access to existing workspace files
	repo.members["ws-1"] = append(repo.members["ws-1"], MemberShareTarget{UserID: "user-4", UserEmail: "newcomer@gmail.com"})
	svc.ShareWorkspaceFilesWithMember(context.Background(), "ws-1", "user-4", "newcomer@gmail.com")
	if len(sharedPayloads) != 2 || sharedPayloads[1]["emailAddress"] != "newcomer@gmail.com" || sharedPayloads[1]["type"] != "user" {
		t.Fatalf("expected newcomer share call, got %+v", sharedPayloads)
	}
}
