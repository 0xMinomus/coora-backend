package schedule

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

type memScheduleRepo struct {
	mu        sync.Mutex
	schedules map[string]Schedule
	reminders map[string]Reminder
}

func newMemScheduleRepo() *memScheduleRepo {
	return &memScheduleRepo{
		schedules: make(map[string]Schedule),
		reminders: make(map[string]Reminder),
	}
}

func (m *memScheduleRepo) ListSchedules(_ context.Context, workspaceID string) ([]Schedule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Schedule{}
	for _, s := range m.schedules {
		if s.WorkspaceID == workspaceID {
			out = append(out, s)
		}
	}
	return out, nil
}

func (m *memScheduleRepo) CreateSchedule(_ context.Context, workspaceID, createdBy, title, description, location, color string, startsAt, endsAt time.Time) (Schedule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := Schedule{
		ID:             uuid.NewString(),
		WorkspaceID:    workspaceID,
		Title:          title,
		Description:    description,
		StartsAt:       startsAt,
		EndsAt:         endsAt,
		LocationOrLink: location,
		Color:          color,
		CreatedBy:      createdBy,
		CreatedAt:      time.Now().UTC(),
		UpdatedAt:      time.Now().UTC(),
	}
	m.schedules[s.ID] = s
	return s, nil
}

func (m *memScheduleRepo) UpdateSchedule(_ context.Context, workspaceID, scheduleID string, title, description, location, color *string, startsAt, endsAt *time.Time) (Schedule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.schedules[scheduleID]
	if !ok || s.WorkspaceID != workspaceID {
		return Schedule{}, ErrScheduleNotFound
	}
	if title != nil {
		s.Title = *title
	}
	if color != nil {
		s.Color = *color
	}
	if endsAt != nil {
		s.EndsAt = *endsAt
	}
	if startsAt != nil {
		s.StartsAt = *startsAt
	}
	if !s.EndsAt.After(s.StartsAt) {
		return Schedule{}, ErrInvalidTimeRange
	}
	m.schedules[scheduleID] = s
	return s, nil
}

func (m *memScheduleRepo) DeleteSchedule(_ context.Context, workspaceID, scheduleID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.schedules[scheduleID]
	if !ok || s.WorkspaceID != workspaceID {
		return ErrScheduleNotFound
	}
	delete(m.schedules, scheduleID)
	return nil
}

func (m *memScheduleRepo) ListAvailabilities(_ context.Context, _ string) ([]Availability, error) {
	return []Availability{}, nil
}
func (m *memScheduleRepo) CreateAvailability(_ context.Context, _, _ string, _, _ time.Time, _ string) (Availability, error) {
	return Availability{}, nil
}
func (m *memScheduleRepo) DeleteAvailability(_ context.Context, _, _, _ string) error { return nil }

func (m *memScheduleRepo) ListReminders(_ context.Context, workspaceID string) ([]Reminder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Reminder{}
	for _, r := range m.reminders {
		if r.WorkspaceID == workspaceID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *memScheduleRepo) CreateReminder(_ context.Context, workspaceID, targetType, targetID string, remindAt time.Time) (Reminder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if targetType == "schedule" {
		s, ok := m.schedules[targetID]
		if !ok || s.WorkspaceID != workspaceID {
			return Reminder{}, ErrReminderTargetNotFound
		}
	}
	r := Reminder{
		ID:             uuid.NewString(),
		WorkspaceID:    workspaceID,
		TargetType:     targetType,
		TargetID:       targetID,
		RemindAt:       remindAt,
		DeliveryStatus: "pending",
		CreatedAt:      time.Now().UTC(),
	}
	m.reminders[r.ID] = r
	return r, nil
}

func (m *memScheduleRepo) UpdateReminderStatus(_ context.Context, workspaceID, reminderID, status string) (Reminder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.reminders[reminderID]
	if !ok || r.WorkspaceID != workspaceID {
		return Reminder{}, ErrReminderNotFound
	}
	r.DeliveryStatus = status
	m.reminders[reminderID] = r
	return r, nil
}

func TestScheduleAndReminderHandlers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newMemScheduleRepo()
	h := NewHandler(repo, nil)
	wsID := uuid.NewString()

	r := gin.New()
	wsGroup := r.Group("/api/v1/workspaces/:workspaceId", func(c *gin.Context) {
		c.Set(auth.ContextUserIDKey, "user-1")
		c.Next()
	})
	h.RegisterRoutes(wsGroup)

	// Invalid range ends_at <= starts_at -> 400
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/schedules", bytes.NewBufferString(`{"title":"Sync","starts_at":"2026-11-21T10:00:00Z","ends_at":"2026-11-21T09:00:00Z"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 invalid time range, got %d", w.Code)
	}

	// Create valid schedule -> 201
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/schedules", bytes.NewBufferString(`{"title":"Sprint Sync","starts_at":"2026-11-21T10:00:00Z","ends_at":"2026-11-21T11:00:00Z"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 schedule, got %d: %s", w.Code, w.Body.String())
	}
	var sResp struct {
		Data Schedule `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &sResp)

	// Create reminder -> 201
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/reminders", bytes.NewBufferString(`{"target_type":"schedule","target_id":"`+sResp.Data.ID+`","remind_at":"2026-11-21T09:30:00Z"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 reminder, got %d", w.Code)
	}

	// BE-04: cross-workspace reminder target -> 404
	otherWS := uuid.NewString()
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+otherWS+"/reminders", bytes.NewBufferString(`{"target_type":"schedule","target_id":"`+sResp.Data.ID+`","remind_at":"2026-11-21T09:30:00Z"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-workspace reminder target, got %d: %s", w.Code, w.Body.String())
	}

	// Unsafe javascript: scheme in location_or_link -> 400
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/schedules", bytes.NewBufferString(`{"title":"XSS","location_or_link":"javascript:alert(1)","starts_at":"2026-11-21T10:00:00Z","ends_at":"2026-11-21T11:00:00Z"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsafe location_or_link scheme, got %d: %s", w.Code, w.Body.String())
	}

	// Plain text location remains allowed -> 201
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/schedules", bytes.NewBufferString(`{"title":"Offline Sync","location_or_link":"Ruang 302","starts_at":"2026-11-21T10:00:00Z","ends_at":"2026-11-21T11:00:00Z"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 for plain text location, got %d: %s", w.Code, w.Body.String())
	}
}
