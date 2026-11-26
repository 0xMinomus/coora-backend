package task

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

type memTaskRepo struct {
	mu      sync.Mutex
	tasks   map[string]Task
	members map[string]bool
}

func newMemTaskRepo(wsID, userID string) *memTaskRepo {
	return &memTaskRepo{
		tasks:   make(map[string]Task),
		members: map[string]bool{wsID + ":" + userID: true},
	}
}

func (m *memTaskRepo) IsWorkspaceMember(_ context.Context, workspaceID, userID string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.members[workspaceID+":"+userID], nil
}

func (m *memTaskRepo) List(_ context.Context, workspaceID, statusFilter, assigneeFilter string) ([]Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Task{}
	for _, t := range m.tasks {
		if t.WorkspaceID == workspaceID &&
			(statusFilter == "" || t.Status == statusFilter) &&
			(assigneeFilter == "" || (t.AssigneeID != nil && *t.AssigneeID == assigneeFilter)) {
			out = append(out, t)
		}
	}
	return out, nil
}

func (m *memTaskRepo) Get(_ context.Context, workspaceID, taskID string) (Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[taskID]
	if !ok || t.WorkspaceID != workspaceID {
		return Task{}, ErrTaskNotFound
	}
	return t, nil
}

func (m *memTaskRepo) Create(_ context.Context, in CreateInput) (Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	labels := in.Labels
	if labels == nil {
		labels = []string{}
	}
	t := Task{
		ID:          uuid.NewString(),
		WorkspaceID: in.WorkspaceID,
		Title:       in.Title,
		Description: in.Description,
		Status:      in.Status,
		Priority:    in.Priority,
		Position:    in.Position,
		Labels:      labels,
		AssigneeID:  in.AssigneeID,
		DueAt:       in.DueAt,
		Version:     1,
		CreatedBy:   in.CreatedBy,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	m.tasks[t.ID] = t
	return t, nil
}

func (m *memTaskRepo) Update(_ context.Context, workspaceID, taskID string, in UpdateInput) (Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[taskID]
	if !ok || t.WorkspaceID != workspaceID {
		return Task{}, ErrTaskNotFound
	}
	if in.Version != nil && *in.Version != t.Version {
		return Task{}, ErrVersionConflict
	}
	if in.Title != nil {
		t.Title = *in.Title
	}
	if in.Status != nil {
		t.Status = *in.Status
	}
	if in.Position != nil {
		t.Position = *in.Position
	}
	t.Version++
	t.UpdatedAt = time.Now().UTC()
	m.tasks[taskID] = t
	return t, nil
}

func (m *memTaskRepo) Delete(_ context.Context, workspaceID, taskID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[taskID]
	if !ok || t.WorkspaceID != workspaceID {
		return ErrTaskNotFound
	}
	delete(m.tasks, taskID)
	return nil
}

type spyBroadcaster struct {
	events []string
}

func (s *spyBroadcaster) Broadcast(_, eventType, _ string, _ any) {
	s.events = append(s.events, eventType)
}

func TestKanbanTaskCRUDAndOptimisticLock(t *testing.T) {
	gin.SetMode(gin.TestMode)
	wsID := uuid.NewString()
	userID := uuid.NewString()
	repo := newMemTaskRepo(wsID, userID)
	spy := &spyBroadcaster{}
	h := NewHandler(repo, spy)

	r := gin.New()
	wsGroup := r.Group("/api/v1/workspaces/:workspaceId", func(c *gin.Context) {
		c.Set(auth.ContextUserIDKey, userID)
		c.Next()
	})
	h.RegisterRoutes(wsGroup)

	// Invalid status rejected
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/tasks", bytes.NewBufferString(`{"title":"T1","status":"bogus"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid status, got %d", w.Code)
	}

	// Create task
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/tasks", bytes.NewBufferString(`{"title":"Build Auth","priority":"high","labels":["backend"]}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 create task, got %d: %s", w.Code, w.Body.String())
	}
	var created struct {
		Data Task `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	if created.Data.Status != StatusNotStarted || created.Data.Version != 1 {
		t.Fatalf("unexpected created task defaults: %+v", created.Data)
	}

	// Move Kanban card to in_progress with version=1
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/workspaces/"+wsID+"/tasks/"+created.Data.ID, bytes.NewBufferString(`{"status":"in_progress","position":2,"version":1}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 update task, got %d: %s", w.Code, w.Body.String())
	}

	// Stale version=1 -> 409 Conflict
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/workspaces/"+wsID+"/tasks/"+created.Data.ID, bytes.NewBufferString(`{"status":"completed","version":1}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 version conflict, got %d", w.Code)
	}

	// Delete task
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/workspaces/"+wsID+"/tasks/"+created.Data.ID, nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 delete task, got %d", w.Code)
	}

	if len(spy.events) != 3 || spy.events[0] != "task.created" || spy.events[1] != "task.updated" || spy.events[2] != "task.deleted" {
		t.Fatalf("unexpected broadcast events: %v", spy.events)
	}

	// Verify optional ?assignee_id=me / <uuid> filter
	otherID := uuid.NewString()
	_, _ = repo.Create(context.Background(), CreateInput{WorkspaceID: wsID, Title: "Mine", Status: StatusNotStarted, Priority: "medium", AssigneeID: &userID, CreatedBy: userID})
	_, _ = repo.Create(context.Background(), CreateInput{WorkspaceID: wsID, Title: "Other", Status: StatusNotStarted, Priority: "medium", AssigneeID: &otherID, CreatedBy: userID})

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/workspaces/"+wsID+"/tasks?assignee_id=me", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 list assignee_id=me, got %d: %s", w.Code, w.Body.String())
	}
	var listResp struct {
		Data []Task `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &listResp)
	if len(listResp.Data) != 1 || listResp.Data[0].Title != "Mine" {
		t.Fatalf("expected only task assigned to me, got %+v", listResp.Data)
	}
}
