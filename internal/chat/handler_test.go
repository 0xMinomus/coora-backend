package chat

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

type memChatRepo struct {
	mu   sync.Mutex
	msgs []Message
}

func (m *memChatRepo) List(_ context.Context, workspaceID, channel string, limit int, _ *time.Time) ([]Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if channel == "" {
		channel = "general"
	}
	var out []Message
	for _, msg := range m.msgs {
		if msg.WorkspaceID == workspaceID && msg.Channel == channel {
			out = append(out, msg)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (m *memChatRepo) Create(_ context.Context, workspaceID, channel, senderID, content string, replyToID *string) (Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if channel == "" {
		channel = "general"
	}
	msg := Message{
		ID:          uuid.NewString(),
		WorkspaceID: workspaceID,
		Channel:     channel,
		SenderID:    senderID,
		Content:     content,
		ReplyToID:   replyToID,
		CreatedAt:   time.Now().UTC(),
	}
	m.msgs = append(m.msgs, msg)
	return msg, nil
}

func (m *memChatRepo) Update(_ context.Context, workspaceID, messageID, senderID, content string) (Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, msg := range m.msgs {
		if msg.WorkspaceID == workspaceID && msg.ID == messageID {
			if msg.SenderID != senderID {
				return Message{}, ErrForbidden
			}
			now := time.Now().UTC()
			m.msgs[i].Content = content
			m.msgs[i].EditedAt = &now
			return m.msgs[i], nil
		}
	}
	return Message{}, ErrMessageNotFound
}

func (m *memChatRepo) Delete(_ context.Context, workspaceID, messageID, senderID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, msg := range m.msgs {
		if msg.WorkspaceID == workspaceID && msg.ID == messageID {
			if msg.SenderID != senderID {
				return ErrForbidden
			}
			m.msgs = append(m.msgs[:i], m.msgs[i+1:]...)
			return nil
		}
	}
	return ErrMessageNotFound
}

func TestChatMessageAuthorOwnershipAndCRUD(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &memChatRepo{}
	h := NewHandler(repo, nil)
	wsID := uuid.NewString()
	actor := "user-1"

	r := gin.New()
	wsGroup := r.Group("/api/v1/workspaces/:workspaceId", func(c *gin.Context) {
		c.Set(auth.ContextUserIDKey, actor)
		c.Next()
	})
	h.RegisterRoutes(wsGroup)

	// Send message
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+wsID+"/messages", bytes.NewBufferString(`{"content":"Hello team"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 message, got %d", w.Code)
	}
	var created struct {
		Data Message `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)

	// Another user cannot edit/delete -> 403
	actor = "user-2"
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/workspaces/"+wsID+"/messages/"+created.Data.ID, bytes.NewBufferString(`{"content":"tamper"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 editing others message, got %d", w.Code)
	}

	// Original author edits & deletes -> 200
	actor = "user-1"
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/workspaces/"+wsID+"/messages/"+created.Data.ID, bytes.NewBufferString(`{"content":"Hello team!"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 edit message, got %d", w.Code)
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/workspaces/"+wsID+"/messages/"+created.Data.ID, nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 delete message, got %d", w.Code)
	}
}
