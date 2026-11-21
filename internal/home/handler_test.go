package home

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/gin-gonic/gin"
)

type stubRepo struct {
	gotUserID           string
	gotIncludeCompleted bool
	summary             Summary
}

func (s *stubRepo) GetSummary(_ context.Context, userID string, includeCompleted bool) (Summary, error) {
	s.gotUserID = userID
	s.gotIncludeCompleted = includeCompleted
	return s.summary, nil
}

func TestHomeSummaryAndUrgencySorting(t *testing.T) {
	gin.SetMode(gin.TestMode)
	now := time.Now().UTC()
	overdueAt := now.Add(-2 * time.Hour)
	dueSoonAt := now.Add(6 * time.Hour)
	upcomingAt := now.Add(72 * time.Hour)

	tasks := []HomeTask{
		{ID: "t3", Title: "Later", Status: "not_started", DueAt: &upcomingAt, Urgency: ClassifyUrgency("not_started", &upcomingAt, now)},
		{ID: "t4", Title: "No Date", Status: "not_started", DueAt: nil, Urgency: ClassifyUrgency("not_started", nil, now)},
		{ID: "t1", Title: "Late", Status: "in_progress", DueAt: &overdueAt, Urgency: ClassifyUrgency("in_progress", &overdueAt, now)},
		{ID: "t2", Title: "Soon", Status: "not_started", DueAt: &dueSoonAt, Urgency: ClassifyUrgency("not_started", &dueSoonAt, now)},
	}
	SortHomeTasks(tasks)
	if tasks[0].ID != "t1" || tasks[1].ID != "t2" || tasks[2].ID != "t3" || tasks[3].ID != "t4" {
		t.Fatalf("unexpected task sort order: %+v", tasks)
	}
	if ClassifyUrgency("completed", &overdueAt, now) != "none" {
		t.Fatalf("expected completed task urgency 'none'")
	}

	repo := &stubRepo{
		summary: Summary{
			Onboarding:          OnboardingStatus{HasWorkspace: true, GoogleConnected: true},
			Workspaces:          []WorkspaceSummary{{ID: "ws-1", Name: "Kelompok A", ProgressPercent: 50}},
			MyTasks:             tasks,
			UnreadNotifications: 2,
		},
	}

	r := gin.New()
	protected := r.Group("/api/v1", func(c *gin.Context) {
		c.Set(auth.ContextUserIDKey, "user-123")
		c.Next()
	})
	NewHandler(repo).RegisterRoutes(protected)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/home?include_completed=true", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if repo.gotUserID != "user-123" || !repo.gotIncludeCompleted {
		t.Fatalf("unexpected repo args: user=%s includeCompleted=%v", repo.gotUserID, repo.gotIncludeCompleted)
	}

	var resp struct {
		Data Summary `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(resp.Data.Workspaces) != 1 || resp.Data.UnreadNotifications != 2 {
		t.Fatalf("unexpected summary payload: %+v", resp.Data)
	}
}
