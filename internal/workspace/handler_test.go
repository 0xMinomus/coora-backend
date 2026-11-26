package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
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

func (m *memWSRepo) Update(_ context.Context, workspaceID, actorUserID string, name, description *string) (Workspace, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ws, ok := m.spaces[workspaceID]
	if !ok {
		return Workspace{}, ErrWorkspaceNotFound
	}
	if name != nil && strings.TrimSpace(*name) != "" {
		ws.Name = strings.TrimSpace(*name)
	}
	if description != nil {
		ws.Description = strings.TrimSpace(*description)
	}
	if mem, ok := m.members[workspaceID][actorUserID]; ok {
		ws.Role = mem.Role
	}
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
	if mem.Role == "owner" && role != "owner" {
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
	if strings.TrimSpace(email) == "" || role != "owner" {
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

func (m *memWSRepo) PreviewInvitation(_ context.Context, plainToken string) (InvitationPreview, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ci, ok := m.invites[plainToken]
	if !ok {
		return InvitationPreview{}, ErrInvitationInvalid
	}
	ws := m.spaces[ci.Invitation.WorkspaceID]
	status := ClassifyInvitationStatus(ci.Invitation.RevokedAt, ci.Invitation.AcceptedAt, ci.Invitation.ExpiresAt, time.Now().UTC())
	return InvitationPreview{
		Status:               status,
		Valid:                status == "valid",
		WorkspaceID:          ws.ID,
		WorkspaceName:        ws.Name,
		WorkspaceDescription: ws.Description,
		InviterName:          "Owner",
		MemberCount:          len(m.members[ws.ID]),
		Role:                 ci.Invitation.Role,
		ExpiresAt:            ci.Invitation.ExpiresAt,
	}, nil
}

func (m *memWSRepo) AcceptInvitation(_ context.Context, plainToken, userID, userEmail string) (Workspace, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ci, ok := m.invites[plainToken]
	if !ok || ci.Invitation.RevokedAt != nil || time.Now().UTC().After(ci.Invitation.ExpiresAt) {
		return Workspace{}, ErrInvitationInvalid
	}
	if ci.Invitation.Email != "" {
		if ci.Invitation.AcceptedAt != nil {
			return Workspace{}, ErrInvitationInvalid
		}
		if !strings.EqualFold(ci.Invitation.Email, strings.TrimSpace(userEmail)) {
			return Workspace{}, ErrForbidden
		}
	}
	now := time.Now().UTC()
	if ci.Invitation.Email != "" {
		ci.Invitation.AcceptedAt = &now
		m.invites[plainToken] = ci
	}
	m.members[ci.Invitation.WorkspaceID][userID] = Member{WorkspaceID: ci.Invitation.WorkspaceID, UserID: userID, Role: ci.Invitation.Role, JoinedAt: now}
	ws := m.spaces[ci.Invitation.WorkspaceID]
	ws.Role = ci.Invitation.Role
	return ws, nil
}

func TestWorkspaceRBACAndInvitations(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newMemWSRepo()
	h := NewHandler(repo)

	ownerID := uuid.NewString()
	actorID := ownerID
	actorEmail := "owner@example.com"

	r := gin.New()
	h.RegisterPublicRoutes(r.Group("/api/v1"))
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

	// 3b. Public invitation preview (unauthenticated F-08) -> valid
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/invitations/preview?token="+invResp.Data.Token, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 invitation preview, got %d: %s", w.Code, w.Body.String())
	}
	var prevResp struct {
		Data InvitationPreview `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &prevResp)
	if !prevResp.Data.Valid || prevResp.Data.Status != "valid" || prevResp.Data.WorkspaceName != "Team Alpha" || prevResp.Data.MemberCount != 1 {
		t.Fatalf("unexpected invitation preview: %+v", prevResp.Data)
	}

	// Unknown token -> 404
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/invitations/preview?token=unknown-token", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 unknown invite token, got %d", w.Code)
	}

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

	// 5b. Open invitation link (no email) remains valid & reusable for other members!
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/invitations/preview?token="+invResp.Data.Token, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 post-accept preview for open invite, got %d", w.Code)
	}
	var openPrev struct {
		Data InvitationPreview `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &openPrev)
	if !openPrev.Data.Valid || openPrev.Data.Status != "valid" {
		t.Fatalf("expected open invite to stay valid after first use, got %+v", openPrev.Data)
	}

	// Second user accepts the exact same open invitation link -> 200
	actorID = uuid.NewString()
	actorEmail = "member2@example.com"
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/invitations/accept", bytes.NewBufferString(`{"token":"`+invResp.Data.Token+`"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected second member to accept reusable invite link, got %d: %s", w.Code, w.Body.String())
	}

	// 5c. Email-targeted invitation remains single-use -> preview becomes accepted (valid=false)
	actorID = ownerID
	actorEmail = "owner@example.com"
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/invitations", bytes.NewBufferString(`{"email":"single@example.com","role":"member"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 targeted invite, got %d: %s", w.Code, w.Body.String())
	}
	var singleInv struct {
		Data CreatedInvitation `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &singleInv)

	actorID = uuid.NewString()
	actorEmail = "single@example.com"
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/invitations/accept", bytes.NewBufferString(`{"token":"`+singleInv.Data.Token+`"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 accepting targeted invite, got %d: %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/invitations/preview?token="+singleInv.Data.Token, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 post-accept preview, got %d", w.Code)
	}
	var usedPrev struct {
		Data InvitationPreview `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &usedPrev)
	if usedPrev.Data.Valid || usedPrev.Data.Status != "accepted" {
		t.Fatalf("expected accepted/invalid preview for email-targeted invite, got %+v", usedPrev.Data)
	}
	past := time.Now().UTC().Add(-time.Minute)
	future := time.Now().UTC().Add(time.Minute)
	if ClassifyInvitationStatus(&past, nil, future, time.Now().UTC()) != "revoked" ||
		ClassifyInvitationStatus(nil, nil, past, time.Now().UTC()) != "expired" {
		t.Fatalf("unexpected ClassifyInvitationStatus result")
	}

	// 6. Member cannot create or list invitations -> 403
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/invitations", bytes.NewBufferString(`{}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member creating invite, got %d", w.Code)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/"+wsID+"/invitations", nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member listing invitations, got %d", w.Code)
	}

	// 7. BE-07: Owner listing invitations succeeds (200), and open invitation forces role=member
	actorID = ownerID
	actorEmail = "owner@example.com"
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/"+wsID+"/invitations", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for owner listing invitations, got %d", w.Code)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/invitations", bytes.NewBufferString(`{"email":"","role":"owner"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 for open invitation, got %d: %s", w.Code, w.Body.String())
	}
	var openOwnerAttempt struct {
		Data CreatedInvitation `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &openOwnerAttempt)
	if openOwnerAttempt.Data.Invitation.Role != "member" {
		t.Fatalf("expected open invite to downgrade role=owner to member, got %q", openOwnerAttempt.Data.Invitation.Role)
	}

	// 8. BE-03: RemoveMember triggers eviction hook
	var evictedWS, evictedUser string
	h.SetEvictHooks(func(ws, uid string) {
		evictedWS = ws
		evictedUser = uid
	}, nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/v1/workspaces/"+wsID+"/members/"+memberID, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 removing member, got %d: %s", w.Code, w.Body.String())
	}
	if evictedWS != wsID || evictedUser != memberID {
		t.Fatalf("expected eviction hook for (%s, %s), got (%s, %s)", wsID, memberID, evictedWS, evictedUser)
	}

	// PATCH workspace preserves description when omitted & returns my_role; owner cannot demote last owner (409)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/workspaces/"+wsID, bytes.NewBufferString(`{"description":"Keep me"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 setting description, got %d", w.Code)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/workspaces/"+wsID, bytes.NewBufferString(`{"name":"Team Alpha Renamed"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 renaming workspace, got %d", w.Code)
	}
	var updWS struct {
		Data Workspace `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &updWS)
	if updWS.Data.Description != "Keep me" || updWS.Data.Role != "owner" || updWS.Data.Name != "Team Alpha Renamed" {
		t.Fatalf("unexpected updated workspace response: %+v", updWS.Data)
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/workspaces/"+wsID+"/members/"+ownerID, bytes.NewBufferString(`{"role":"member"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 demoting last owner, got %d: %s", w.Code, w.Body.String())
	}
}
