package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type memWSRepo struct {
	mu      sync.Mutex
	spaces  map[string]Workspace
	members map[string]map[string]Member
	invites map[string]CreatedInvitation
}

func newMemWSRepo() *memWSRepo {
	return &memWSRepo{
		spaces:  make(map[string]Workspace),
		members: make(map[string]map[string]Member),
		invites: make(map[string]CreatedInvitation),
	}
}

func (m *memWSRepo) Create(_ context.Context, userID, name, description string) (Workspace, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	ws := Workspace{ID: uuid.NewString(), Name: name, Description: description, CreatedBy: userID, Role: "owner", CreatedAt: now, UpdatedAt: now}
	m.spaces[ws.ID] = ws
	m.members[ws.ID] = map[string]Member{
		userID: {WorkspaceID: ws.ID, UserID: userID, Role: "owner", JoinedAt: now},
	}
	return ws, nil
}

func (m *memWSRepo) ListForUser(_ context.Context, userID string) ([]Workspace, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Workspace
	for id, ws := range m.spaces {
		if mem, ok := m.members[id][userID]; ok {
			ws.Role = mem.Role
			out = append(out, ws)
		}
	}
	return out, nil
}

func (m *memWSRepo) GetForUser(_ context.Context, workspaceID, userID string) (Workspace, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ws, ok := m.spaces[workspaceID]
	if !ok {
		return Workspace{}, ErrWorkspaceNotFound
	}
	mem, ok := m.members[workspaceID][userID]
	if !ok {
		return Workspace{}, ErrWorkspaceNotFound
	}
	ws.Role = mem.Role
	return ws, nil
}

func (m *memWSRepo) Update(_ context.Context, workspaceID, name, description string) (Workspace, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ws, ok := m.spaces[workspaceID]
	if !ok {
		return Workspace{}, ErrWorkspaceNotFound
	}
	if name != "" {
		ws.Name = name
	}
	ws.Description = description
	m.spaces[workspaceID] = ws
	return ws, nil
}

func (m *memWSRepo) Delete(_ context.Context, workspaceID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.spaces, workspaceID)
	return nil
}

func (m *memWSRepo) GetMemberRole(_ context.Context, workspaceID, userID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mem, ok := m.members[workspaceID][userID]
	if !ok {
		return "", ErrForbidden
	}
	return mem.Role, nil
}

func (m *memWSRepo) IsMember(ctx context.Context, workspaceID, userID string) (bool, error) {
	_, err := m.GetMemberRole(ctx, workspaceID, userID)
	return err == nil, nil
}

func (m *memWSRepo) ListMembers(_ context.Context, workspaceID string) ([]Member, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Member
	for _, mem := range m.members[workspaceID] {
		out = append(out, mem)
	}
	return out, nil
}

func (m *memWSRepo) UpdateMemberRole(_ context.Context, workspaceID, targetUserID, role string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	mem, ok := m.members[workspaceID][targetUserID]
	if !ok {
		return ErrMemberNotFound
	}
	mem.Role = role
	m.members[workspaceID][targetUserID] = mem
	return nil
}

func (m *memWSRepo) RemoveMember(_ context.Context, workspaceID, targetUserID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	mem, ok := m.members[workspaceID][targetUserID]
	if !ok {
		return ErrMemberNotFound
	}
	if mem.Role == "owner" {
		owners := 0
		for _, v := range m.members[workspaceID] {
			if v.Role == "owner" {
				owners++
			}
		}
		if owners <= 1 {
			return ErrCannotRemoveOwner
		}
	}
	delete(m.members[workspaceID], targetUserID)
	return nil
}

func (m *memWSRepo) CreateInvitation(_ context.Context, workspaceID, createdBy, email, role string, ttl time.Duration) (CreatedInvitation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if role != "owner" {
		role = "member"
	}
	tok := "tok-" + uuid.NewString()
	ci := CreatedInvitation{
		Invitation: Invitation{ID: uuid.NewString(), WorkspaceID: workspaceID, CreatedBy: createdBy, Email: email, Role: role, ExpiresAt: time.Now().UTC().Add(ttl)},
		Token:      tok,
	}
	m.invites[tok] = ci
	return ci, nil
}

func (m *memWSRepo) ListInvitations(_ context.Context, workspaceID string) ([]Invitation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Invitation
	for _, ci := range m.invites {
		if ci.Invitation.WorkspaceID == workspaceID {
			out = append(out, ci.Invitation)
		}
	}
	return out, nil
}

func (m *memWSRepo) RevokeInvitation(_ context.Context, _, _ string) error { return nil }

func (m *memWSRepo) AcceptInvitation(_ context.Context, plainToken, userID, _ string) (Workspace, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ci, ok := m.invites[plainToken]
	if !ok || ci.Invitation.AcceptedAt != nil {
		return Workspace{}, ErrInvitationInvalid
	}
	now := time.Now().UTC()
	ci.Invitation.AcceptedAt = &now
	m.invites[plainToken] = ci
	m.members[ci.Invitation.WorkspaceID][userID] = Member{WorkspaceID: ci.Invitation.WorkspaceID, UserID: userID, Role: ci.Invitation.Role, JoinedAt: now}
	ws := m.spaces[ci.Invitation.WorkspaceID]
	ws.Role = ci.Invitation.Role
	return ws, nil
}

func TestWorkspaceRBACAndInvitations(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newMemWSRepo()
	h := NewHandler(repo)

	actorID := uuid.NewString()
	actorEmail := "owner@example.com"

	r := gin.New()
	protected := r.Group("/api/v1", func(c *gin.Context) {
		c.Set(auth.ContextUserIDKey, actorID)
		c.Set(auth.ContextUserEmailKey, actorEmail)
		c.Next()
	})
	h.RegisterRootRoutes(protected)
	wsGroup := protected.Group("/workspaces/:workspaceId", RequireMember(repo))
	h.RegisterWorkspaceRoutes(wsGroup)

	// 1. Create workspace
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces", bytes.NewBufferString(`{"name":"Team Alpha"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 workspace, got %d", w.Code)
	}
	var wsResp struct {
		Data Workspace `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &wsResp)
	wsID := wsResp.Data.ID

	// 2. Last owner cannot be removed -> 409
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/workspaces/"+wsID+"/members/"+actorID, nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 removing last owner, got %d", w.Code)
	}

	// 3. Create invitation as owner -> 201
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/invitations", bytes.NewBufferString(`{"role":"member"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 invitation, got %d", w.Code)
	}
	var invResp struct {
		Data CreatedInvitation `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &invResp)

	// 4. Non-member blocked -> 403
	memberID := uuid.NewString()
	actorID = memberID
	actorEmail = "member@example.com"
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/"+wsID, nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-member, got %d", w.Code)
	}

	// 5. Accept invitation -> 200
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/invitations/accept", bytes.NewBufferString(`{"token":"`+invResp.Data.Token+`"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 accept invitation, got %d: %s", w.Code, w.Body.String())
	}

	// 6. Member cannot create invitation -> 403
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/invitations", bytes.NewBufferString(`{}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member creating invite, got %d", w.Code)
	}
}
