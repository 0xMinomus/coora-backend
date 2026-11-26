package checkin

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
	"github.com/0xMinomus/coora-backend/internal/notification"
	"github.com/0xMinomus/coora-backend/internal/workspace"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type memCheckinRepo struct {
	mu       sync.Mutex
	tasks    map[string]TaskSummary
	checkins map[string]Checkin
}

func (m *memCheckinRepo) GetTaskSummary(_ context.Context, _, taskID string) (TaskSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[taskID]
	if !ok {
		return TaskSummary{}, ErrTaskNotFound
	}
	return t, nil
}

func (m *memCheckinRepo) ListByTask(_ context.Context, workspaceID, taskID string) ([]Checkin, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Checkin{}
	for _, c := range m.checkins {
		if c.WorkspaceID == workspaceID && c.TaskID == taskID {
			out = append(out, c)
		}
	}
	return out, nil
}

func (m *memCheckinRepo) ListBlockers(_ context.Context, workspaceID, statusFilter string) ([]Checkin, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Checkin{}
	for _, c := range m.checkins {
		if c.WorkspaceID == workspaceID && (c.HasBlocker || c.NeedsHelp) {
			if statusFilter == "" || statusFilter == "all" || c.BlockerStatus == statusFilter {
				out = append(out, c)
			}
		}
	}
	return out, nil
}

func (m *memCheckinRepo) Create(_ context.Context, in CreateInput) (Checkin, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	c := Checkin{
		ID:              uuid.NewString(),
		WorkspaceID:     in.WorkspaceID,
		TaskID:          in.TaskID,
		TaskTitle:       m.tasks[in.TaskID].Title,
		AuthorID:        in.AuthorID,
		ProgressPercent: in.ProgressPercent,
		Note:            in.Note,
		HasBlocker:      in.HasBlocker,
		BlockerText:     in.BlockerText,
		NeedsHelp:       in.NeedsHelp,
		BlockerStatus:   in.BlockerStatus,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	m.checkins[c.ID] = c
	return c, nil
}

func (m *memCheckinRepo) FollowUp(_ context.Context, workspaceID, checkinID, coordinatorID, blockerStatus string, coordinatorNote *string) (Checkin, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.checkins[checkinID]
	if !ok || c.WorkspaceID != workspaceID {
		return Checkin{}, ErrCheckinNotFound
	}
	if blockerStatus != "" {
		c.BlockerStatus = blockerStatus
		if blockerStatus == "resolved" {
			now := time.Now().UTC()
			c.ResolvedBy = &coordinatorID
			c.ResolvedAt = &now
		} else {
			c.ResolvedBy = nil
			c.ResolvedAt = nil
		}
	}
	if coordinatorNote != nil {
		c.CoordinatorNote = strings.TrimSpace(*coordinatorNote)
	}
	c.UpdatedAt = time.Now().UTC()
	m.checkins[checkinID] = c
	return c, nil
}

type spyNotifier struct {
	sent []notification.CreateInput
}

func (s *spyNotifier) Notify(_ context.Context, in notification.CreateInput) (bool, error) {
	s.sent = append(s.sent, in)
	return true, nil
}

func TestCheckinAndBlockerResolution(t *testing.T) {
	gin.SetMode(gin.TestMode)
	wsID := uuid.NewString()
	taskID := uuid.NewString()
	repo := &memCheckinRepo{
		tasks: map[string]TaskSummary{
			taskID: {ID: taskID, Title: "Integrate OAuth", CreatedBy: "owner-1"},
		},
		checkins: make(map[string]Checkin),
	}
	spy := &spyNotifier{}
	h := NewHandler(repo, spy, nil)

	currentUser := "member-1"
	currentRole := "member"

	r := gin.New()
	wsGroup := r.Group("/api/v1/workspaces/:workspaceId", func(c *gin.Context) {
		c.Set(auth.ContextUserIDKey, currentUser)
		c.Set(workspace.ContextRoleKey, currentRole)
		c.Next()
	})
	h.RegisterRoutes(wsGroup)

	// Invalid progress > 100 -> 400
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/tasks/"+taskID+"/checkins", bytes.NewBufferString(`{"progress_percent":120}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 invalid progress, got %d", w.Code)
	}

	// Member reports blocker -> 201 and notifies owner-1
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/tasks/"+taskID+"/checkins", bytes.NewBufferString(`{"progress_percent":40,"note":"stuck","has_blocker":true,"blocker_text":"Need Google Client ID","needs_help":true}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 checkin, got %d: %s", w.Code, w.Body.String())
	}
	var created struct {
		Data Checkin `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	if created.Data.BlockerStatus != "open" || len(spy.sent) != 1 || spy.sent[0].Kind != notification.KindBlockerReported {
		t.Fatalf("expected open blocker and notification, got %+v sent=%+v", created.Data, spy.sent)
	}

	// Member cannot follow-up/resolve blocker -> 403
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/workspaces/"+wsID+"/checkins/"+created.Data.ID, bytes.NewBufferString(`{"blocker_status":"resolved"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-owner follow-up, got %d", w.Code)
	}

	// Owner resolves blocker -> 200 and notifies member-1
	currentUser = "owner-1"
	currentRole = "owner"
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/workspaces/"+wsID+"/checkins/"+created.Data.ID, bytes.NewBufferString(`{"blocker_status":"resolved","coordinator_note":"Added test user & env"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 followUp, got %d: %s", w.Code, w.Body.String())
	}
	if len(spy.sent) != 2 || spy.sent[1].Kind != notification.KindBlockerResolved {
		t.Fatalf("expected blocker_resolved notification, got %+v", spy.sent)
	}
}
