package notification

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
	"github.com/0xMinomus/coora-backend/internal/webpush"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type memNotifRepo struct {
	mu        sync.Mutex
	items     []Notification
	dueTasks  []DueTask
	reminders []DueReminder
	pushSubs  map[string][]webpush.Subscription
}

func (m *memNotifRepo) CreateIdempotent(_ context.Context, in CreateInput) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, existing := range m.items {
		if existing.UserID == in.UserID && existing.DedupKey == in.DedupKey {
			return false, nil
		}
	}
	m.items = append(m.items, Notification{
		ID:          uuid.NewString(),
		WorkspaceID: in.WorkspaceID,
		UserID:      in.UserID,
		TaskID:      in.TaskID,
		ScheduleID:  in.ScheduleID,
		Kind:        in.Kind,
		Title:       in.Title,
		Body:        in.Body,
		DedupKey:    in.DedupKey,
		CreatedAt:   time.Now().UTC(),
	})
	return true, nil
}

func (m *memNotifRepo) ListForUser(_ context.Context, userID, workspaceID string, unreadOnly bool, limit int) ([]Notification, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Notification
	var unread int64
	for _, item := range m.items {
		if item.UserID != userID {
			continue
		}
		if workspaceID != "" && item.WorkspaceID != workspaceID {
			continue
		}
		if !item.IsRead {
			unread++
		}
		if unreadOnly && item.IsRead {
			continue
		}
		out = append(out, item)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, unread, nil
}

func (m *memNotifRepo) MarkRead(_ context.Context, userID, notificationID string) (Notification, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.items {
		if m.items[i].ID == notificationID && m.items[i].UserID == userID {
			now := time.Now().UTC()
			m.items[i].IsRead = true
			m.items[i].ReadAt = &now
			return m.items[i], nil
		}
	}
	return Notification{}, ErrNotFound
}

func (m *memNotifRepo) MarkAllRead(_ context.Context, userID, workspaceID string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var count int64
	now := time.Now().UTC()
	for i := range m.items {
		if m.items[i].UserID == userID && !m.items[i].IsRead && (workspaceID == "" || m.items[i].WorkspaceID == workspaceID) {
			m.items[i].IsRead = true
			m.items[i].ReadAt = &now
			count++
		}
	}
	return count, nil
}

func (m *memNotifRepo) ListDueTasks(_ context.Context, workspaceID string, cutoff time.Time) ([]DueTask, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []DueTask
	for _, t := range m.dueTasks {
		if t.Status == "completed" {
			continue
		}
		if workspaceID != "" && t.WorkspaceID != workspaceID {
			continue
		}
		if !t.DueAt.After(cutoff) {
			out = append(out, t)
		}
	}
	return out, nil
}

func (m *memNotifRepo) ListDueReminders(_ context.Context, _ string, _ time.Time) ([]DueReminder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]DueReminder(nil), m.reminders...), nil
}

func (m *memNotifRepo) MarkReminderSent(_ context.Context, _ string) error { return nil }
func (m *memNotifRepo) CancelTaskReminders(_ context.Context, _, _ string) error {
	return nil
}

func (m *memNotifRepo) UpsertPushSubscription(_ context.Context, userID, endpoint, p256dh, authSecret, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pushSubs == nil {
		m.pushSubs = make(map[string][]webpush.Subscription)
	}
	m.pushSubs[userID] = append(m.pushSubs[userID], webpush.Subscription{Endpoint: endpoint, P256DH: p256dh, AuthSecret: authSecret})
	return nil
}

func (m *memNotifRepo) DeletePushSubscription(_ context.Context, userID, endpoint string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if endpoint == "" {
		delete(m.pushSubs, userID)
		return nil
	}
	subs := m.pushSubs[userID]
	for i, s := range subs {
		if s.Endpoint == endpoint {
			m.pushSubs[userID] = append(subs[:i], subs[i+1:]...)
			break
		}
	}
	return nil
}

func (m *memNotifRepo) ListUserPushSubscriptions(_ context.Context, userID string) ([]webpush.Subscription, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]webpush.Subscription(nil), m.pushSubs[userID]...), nil
}

func (m *memNotifRepo) ListWorkspaceOtherMemberIDs(_ context.Context, _, _ string) ([]string, error) {
	return nil, nil
}

func (m *memNotifRepo) EnsureVAPIDKeys(_ context.Context, _, _ string) (webpush.KeyPair, error) {
	return webpush.GenerateVAPIDKeys()
}

func TestProcessDeadlinesIdempotencyAndDeadlineUpdate(t *testing.T) {
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	assignee := "user-assignee"
	repo := &memNotifRepo{
		dueTasks: []DueTask{
			{ID: "t-upcoming", WorkspaceID: "ws-1", Title: "Draft PRD", Status: "in_progress", AssigneeID: &assignee, CreatedBy: "owner", DueAt: now.Add(3 * time.Hour)},
			{ID: "t-overdue", WorkspaceID: "ws-1", Title: "Fix Auth", Status: "not_started", CreatedBy: "owner", DueAt: now.Add(-1 * time.Hour)},
			{ID: "t-done", WorkspaceID: "ws-1", Title: "Completed Task", Status: "completed", CreatedBy: "owner", DueAt: now.Add(-2 * time.Hour)},
		},
	}

	svc := NewService(repo)
	sum, err := svc.ProcessDeadlines(context.Background(), "ws-1", now, 24*time.Hour)
	if err != nil {
		t.Fatalf("ProcessDeadlines: %v", err)
	}
	if sum.NotificationsCreated != 2 || sum.DuplicatesSkipped != 0 {
		t.Fatalf("expected 2 created (completed skipped), got %+v", sum)
	}

	// Retry immediately -> 0 new, 2 duplicates skipped.
	sum2, err := svc.ProcessDeadlines(context.Background(), "ws-1", now, 24*time.Hour)
	if err != nil {
		t.Fatalf("ProcessDeadlines retry: %v", err)
	}
	if sum2.NotificationsCreated != 0 || sum2.DuplicatesSkipped != 2 {
		t.Fatalf("expected idempotent retry, got %+v", sum2)
	}

	// Update deadline of t-upcoming -> new due_at gets reminded cleanly.
	repo.dueTasks[0].DueAt = now.Add(10 * time.Hour)
	sum3, err := svc.ProcessDeadlines(context.Background(), "ws-1", now, 24*time.Hour)
	if err != nil {
		t.Fatalf("ProcessDeadlines after due_at change: %v", err)
	}
	if sum3.NotificationsCreated != 1 {
		t.Fatalf("expected 1 new notification for updated deadline, got %+v", sum3)
	}

	// HTTP endpoints: list, read, read-all, cron secret check
	gin.SetMode(gin.TestMode)
	h := NewHandler(svc, "my-cron-secret")
	r := gin.New()
	api := r.Group("/api/v1")
	h.RegisterCronRoutes(api)
	protected := api.Group("", func(c *gin.Context) {
		c.Set(auth.ContextUserIDKey, "owner")
		c.Next()
	})
	h.RegisterUserRoutes(protected)

	// Cron without secret -> 401
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/internal/reminders/process", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without cron secret, got %d", w.Code)
	}

	// Cron with secret -> 200
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/internal/reminders/process", nil)
	req.Header.Set("X-Cron-Secret", "my-cron-secret")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 with cron secret, got %d", w.Code)
	}

	// List unread notifications for owner
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/notifications?unread_only=true", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 list notifications, got %d", w.Code)
	}
	var listResp struct {
		Data struct {
			Items       []Notification `json:"items"`
			UnreadCount int64          `json:"unread_count"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &listResp)
	if listResp.Data.UnreadCount != 1 || len(listResp.Data.Items) != 1 {
		t.Fatalf("unexpected unread notifications for owner: %+v", listResp.Data)
	}

	// Mark read-all with malformed JSON -> 400 validation_error
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/notifications/read-all", bytes.NewBufferString(`{bad-json`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on malformed JSON read-all, got %d", w.Code)
	}

	// Mark read-all
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/notifications/read-all", bytes.NewBufferString(`{}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 read-all, got %d", w.Code)
	}
}
