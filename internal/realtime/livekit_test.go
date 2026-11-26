package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/net/websocket"
)

func TestLiveKitMintRoomToken(t *testing.T) {
	unconfigured := NewLiveKitSigner("", "", "")
	if _, _, err := unconfigured.MintRoomToken("u1", "Art", "room-1", time.Hour); !errors.Is(err, ErrLiveKitNotConfigured) {
		t.Fatalf("expected ErrLiveKitNotConfigured, got %v", err)
	}

	signer := NewLiveKitSigner("wss://lk.example.com", "devkey", "secret-1234567890")
	tokStr, _, err := signer.MintRoomToken("user-1", "Art", WorkspaceRoomName("ws-42"), time.Hour)
	if err != nil {
		t.Fatalf("mint token failed: %v", err)
	}

	parsed, err := jwt.ParseWithClaims(tokStr, &LiveKitClaims{}, func(token *jwt.Token) (any, error) {
		return []byte("secret-1234567890"), nil
	})
	if err != nil || !parsed.Valid {
		t.Fatalf("failed to verify livekit jwt: %v", err)
	}
	claims := parsed.Claims.(*LiveKitClaims)
	if claims.Issuer != "devkey" || claims.Subject != "user-1" || claims.Name != "Art" {
		t.Fatalf("unexpected registered claims: %+v", claims.RegisteredClaims)
	}
	if !claims.Video.RoomJoin || claims.Video.Room != "coora-ws-ws-42" || !claims.Video.CanPublish || !claims.Video.CanSubscribe {
		t.Fatalf("unexpected video grant: %+v", claims.Video)
	}
}

func TestHubBroadcastIsolation(t *testing.T) {
	hub := NewHub()
	c1 := hub.Register("ws-a", "u1", nil)
	c2 := hub.Register("ws-b", "u2", nil)
	defer hub.Unregister(c1)
	defer hub.Unregister(c2)

	hub.Broadcast("ws-a", "task.created", "u1", map[string]string{"id": "t1"})

	// Drain presence.updated then task.created for c1
	gotTask := false
	for i := 0; i < 3; i++ {
		select {
		case msg := <-c1.send:
			if strings.Contains(string(msg), `"task.created"`) {
				gotTask = true
			}
		default:
		}
	}
	if !gotTask {
		t.Fatal("expected ws-a client to receive task.created event")
	}

	for {
		select {
		case msg := <-c2.send:
			if strings.Contains(string(msg), `"ws-a"`) {
				t.Fatalf("ws-b client must not receive ws-a event, got %s", string(msg))
			}
		default:
			return
		}
	}
}

type stubMembers map[string]bool

func (s stubMembers) IsMember(_ context.Context, workspaceID, userID string) (bool, error) {
	return s[workspaceID+":"+userID], nil
}

type memVoiceRepo struct {
	mu           sync.Mutex
	sessions     map[string]*VoiceSession
	participants map[string]map[string]VoiceParticipant
}

func newMemVoiceRepo() *memVoiceRepo {
	return &memVoiceRepo{
		sessions:     make(map[string]*VoiceSession),
		participants: make(map[string]map[string]VoiceParticipant),
	}
}

func (m *memVoiceRepo) JoinSession(_ context.Context, workspaceID, roomName, userID string) (VoiceSession, []VoiceParticipant, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessions[workspaceID] == nil || m.sessions[workspaceID].Status != "active" {
		m.sessions[workspaceID] = &VoiceSession{
			ID:          "vs-1",
			WorkspaceID: workspaceID,
			RoomName:    roomName,
			Status:      "active",
			StartedBy:   userID,
			StartedAt:   time.Now().UTC(),
		}
	}
	if m.participants[workspaceID] == nil {
		m.participants[workspaceID] = make(map[string]VoiceParticipant)
	}
	m.participants[workspaceID][userID] = VoiceParticipant{WorkspaceID: workspaceID, UserID: userID, JoinedAt: time.Now().UTC()}
	return *m.sessions[workspaceID], m.listLocked(workspaceID), nil
}

func (m *memVoiceRepo) LeaveSession(_ context.Context, workspaceID, userID string) (bool, []VoiceParticipant, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.participants[workspaceID], userID)
	left := m.listLocked(workspaceID)
	if len(left) == 0 && m.sessions[workspaceID] != nil {
		m.sessions[workspaceID].Status = "ended"
		now := time.Now().UTC()
		m.sessions[workspaceID].EndedAt = &now
		return true, left, nil
	}
	return false, left, nil
}

func (m *memVoiceRepo) GetActiveSession(_ context.Context, workspaceID string) (*VoiceSession, []VoiceParticipant, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[workspaceID]
	if s != nil && s.Status != "active" {
		s = nil
	}
	return s, m.listLocked(workspaceID), nil
}

func (m *memVoiceRepo) EndActiveSessions(_ context.Context, workspaceID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.participants, workspaceID)
	if s := m.sessions[workspaceID]; s != nil {
		s.Status = "ended"
	}
	return nil
}

func (m *memVoiceRepo) listLocked(workspaceID string) []VoiceParticipant {
	var out []VoiceParticipant
	for _, p := range m.participants[workspaceID] {
		out = append(out, p)
	}
	return out
}

func TestRealWebSocketAndMultiUserVoiceLifecycle(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tm := auth.NewTokenManager("test-secret-32-chars-minimum-1234", time.Hour, 24*time.Hour)
	tok1, _, _ := tm.IssueAccessToken(auth.User{ID: "u1", Email: "u1@example.com"})
	tok2, _, _ := tm.IssueAccessToken(auth.User{ID: "u2", Email: "u2@example.com"})
	tokOutsider, _, _ := tm.IssueAccessToken(auth.User{ID: "u3", Email: "u3@example.com"})

	members := stubMembers{"ws-1:u1": true, "ws-1:u2": true}
	hub := NewHub()
	lk := NewLiveKitSigner("wss://lk.example.com", "key", "secret")
	voiceRepo := newMemVoiceRepo()
	h := NewHandler(hub, tm, members, lk, voiceRepo)

	r := gin.New()
	api := r.Group("/api/v1")
	h.RegisterWSRoute(api)

	currentUser := "u1"
	wsGroup := api.Group("/workspaces/:workspaceId", func(c *gin.Context) {
		c.Set(auth.ContextUserIDKey, currentUser)
		c.Set(auth.ContextUserEmailKey, currentUser+"@example.com")
		c.Next()
	})
	h.RegisterVoiceRoutes(wsGroup)

	srv := httptest.NewServer(r)
	defer srv.Close()

	// 1. Unauthorized HTTP upgrade -> 401
	resp, err := http.Get(srv.URL + "/api/v1/workspaces/ws-1/ws")
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %v %v", resp, err)
	}
	_ = resp.Body.Close()

	// 2. Non-member -> 403
	resp, err = http.Get(srv.URL + "/api/v1/workspaces/ws-1/ws?token=" + tokOutsider)
	if err != nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for outsider, got %v %v", resp, err)
	}
	_ = resp.Body.Close()

	// 3. Connect real WebSocket over TCP for u1
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/workspaces/ws-1/ws?token=" + tok1
	conn, err := websocket.Dial(wsURL, "", srv.URL)
	if err != nil {
		t.Fatalf("websocket.Dial failed: %v", err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))

	var welcome string
	if err := websocket.Message.Receive(conn, &welcome); err != nil || !strings.Contains(welcome, `"ws.connected"`) {
		t.Fatalf("expected ws.connected frame, got %q err=%v", welcome, err)
	}

	var presence string
	if err := websocket.Message.Receive(conn, &presence); err != nil || !strings.Contains(presence, `"presence.updated"`) {
		t.Fatalf("expected presence.updated frame, got %q err=%v", presence, err)
	}

	// Send ping -> receive pong
	if err := websocket.Message.Send(conn, "ping"); err != nil {
		t.Fatalf("send ping failed: %v", err)
	}
	var pong string
	if err := websocket.Message.Receive(conn, &pong); err != nil || !strings.Contains(pong, `"pong"`) {
		t.Fatalf("expected pong frame, got %q err=%v", pong, err)
	}

	// 4. u1 & u2 join LiveKit voice -> u1 leaves (session remains active for u2!) -> u2 leaves (session ends)
	res, err := http.Post(srv.URL+"/api/v1/workspaces/ws-1/voice/token", "application/json", nil)
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("u1 voice/token failed: %v %v", res, err)
	}
	_ = res.Body.Close()

	// Expect WS broadcast voice.participant_joined on u1's live socket
	var joinFrame string
	if err := websocket.Message.Receive(conn, &joinFrame); err != nil || !strings.Contains(joinFrame, `"voice.participant_joined"`) {
		t.Fatalf("expected voice.participant_joined over WS, got %q err=%v", joinFrame, err)
	}

	currentUser = "u2"
	res, err = http.Post(srv.URL+"/api/v1/workspaces/ws-1/voice/token", "application/json", nil)
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("u2 voice/token failed: %v %v", res, err)
	}
	_ = res.Body.Close()

	// u1 leaves -> session must NOT end yet because u2 is still in
	currentUser = "u1"
	res, err = http.Post(srv.URL+"/api/v1/workspaces/ws-1/voice/leave", "application/json", nil)
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("u1 voice/leave failed: %v %v", res, err)
	}
	var leave1 struct {
		Data struct {
			Ended        bool               `json:"ended"`
			Participants []VoiceParticipant `json:"participants"`
		} `json:"data"`
	}
	_ = json.NewDecoder(res.Body).Decode(&leave1)
	_ = res.Body.Close()
	if leave1.Data.Ended || len(leave1.Data.Participants) != 1 {
		t.Fatalf("expected session active with 1 participant after u1 leaves, got %+v", leave1.Data)
	}

	// u2 leaves -> session ends
	currentUser = "u2"
	res, err = http.Post(srv.URL+"/api/v1/workspaces/ws-1/voice/leave", "application/json", nil)
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("u2 voice/leave failed: %v %v", res, err)
	}
	var leave2 struct {
		Data struct {
			Ended bool `json:"ended"`
		} `json:"data"`
	}
	_ = json.NewDecoder(res.Body).Decode(&leave2)
	_ = res.Body.Close()
	if !leave2.Data.Ended {
		t.Fatal("expected voice session to end when last participant leaves")
	}

	_ = tok2
}

func TestSecurityHubEvictionOriginAndVoiceEndRBAC(t *testing.T) {
	gin.SetMode(gin.TestMode)
	hub := NewHub()
	c1 := hub.Register("ws-1", "u1", nil)
	c2 := hub.Register("ws-2", "u1", nil)

	hub.EvictUser("ws-1", "u1")
	for range c1.send {
	}
	select {
	case _, open := <-c2.send:
		if !open {
			t.Fatal("ws-2 client should remain open after EvictUser on ws-1")
		}
	default:
	}

	hub.EvictAllForUser("u1")
	for range c2.send {
	}

	tm := auth.NewTokenManager("test-secret-key-32bytes-minimum!", 15*time.Minute, 24*time.Hour)
	tok1, _, _ := tm.IssueAccessToken(auth.User{ID: "u1", Email: "u1@example.com"})
	members := stubMembers{"ws-1:u1": true}
	voiceRepo := newMemVoiceRepo()
	h := NewHandler(hub, tm, members, NewLiveKitSigner("wss://lk.example.com", "k", "s"), voiceRepo)
	h.SetSecurityOptions([]string{"https://app.coora.tech"}, nil, nil)

	r := gin.New()
	api := r.Group("/api/v1")
	h.RegisterWSRoute(api)
	role := "member"
	wsGroup := api.Group("/workspaces/:workspaceId", func(c *gin.Context) {
		c.Set(auth.ContextUserIDKey, "u1")
		c.Set("workspace_role", role)
		c.Next()
	})
	h.RegisterVoiceRoutes(wsGroup)

	srv := httptest.NewServer(r)
	defer srv.Close()

	// Disallowed origin on WS handshake -> error / 403
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/workspaces/ws-1/ws?token=" + tok1
	if _, err := websocket.Dial(wsURL, "", "https://evil.example.com"); err == nil {
		t.Fatal("expected WS dial with disallowed origin to fail")
	}

	// BE-07: member cannot POST /voice/end -> 403; owner -> 200
	res, err := http.Post(srv.URL+"/api/v1/workspaces/ws-1/voice/end", "application/json", nil)
	if err != nil {
		t.Fatalf("member voice/end request error: %v", err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for member calling voice/end, got %d", res.StatusCode)
	}

	role = "owner"
	res, err = http.Post(srv.URL+"/api/v1/workspaces/ws-1/voice/end", "application/json", nil)
	if err != nil {
		t.Fatalf("owner voice/end request error: %v", err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for owner calling voice/end, got %d", res.StatusCode)
	}
}

func TestHubConcurrentBroadcastUnregisterNoPanic(t *testing.T) {
	hub := NewHub()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			uid := "u-" + string(rune('a'+id%10))
			c := hub.Register("ws-stress", uid, nil)
			hub.Broadcast("ws-stress", "chat.message_created", uid, map[string]int{"i": id})
			hub.Unregister(c)
		}(i)
	}
	wg.Wait()
}

func TestWebSocketTypingUpdateRelay(t *testing.T) {
	gin.SetMode(gin.TestMode)
	hub := NewHub()
	tm := auth.NewTokenManager("test-secret-key-32bytes-minimum!", 15*time.Minute, 24*time.Hour)
	tok1, _, _ := tm.IssueAccessToken(auth.User{ID: "user-1", Email: "u1@example.com"})
	tok2, _, _ := tm.IssueAccessToken(auth.User{ID: "user-2", Email: "u2@example.com"})
	members := stubMembers{"ws-typ:user-1": true, "ws-typ:user-2": true}
	h := NewHandler(hub, tm, members, NewLiveKitSigner("", "", ""), newMemVoiceRepo())

	r := gin.New()
	h.RegisterWSRoute(r.Group("/api/v1"))
	srv := httptest.NewServer(r)
	defer srv.Close()

	baseWS := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/workspaces/ws-typ/ws?token="
	c1, err := websocket.Dial(baseWS+tok1, "", "http://localhost")
	if err != nil {
		t.Fatalf("dial u1: %v", err)
	}
	defer c1.Close()
	c2, err := websocket.Dial(baseWS+tok2, "", "http://localhost")
	if err != nil {
		t.Fatalf("dial u2: %v", err)
	}
	defer c2.Close()

	// Drain initial ws.connected / presence.updated frames on c2.
	_ = c2.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	for i := 0; i < 4; i++ {
		var tmp string
		if err := websocket.Message.Receive(c2, &tmp); err != nil {
			break
		}
	}
	_ = c2.SetReadDeadline(time.Time{})

	// Invalid typing state is ignored; valid typing & recording states relay as typing.updated with server user-1 identity.
	_ = websocket.Message.Send(c1, `{"type":"typing.update","payload":{"state":"bogus","actor_id":"spoofed"}}`)
	_ = websocket.Message.Send(c1, `{"type":"typing.update","payload":{"state":"typing","actor_id":"spoofed"}}`)

	_ = c2.SetReadDeadline(time.Now().Add(2 * time.Second))
	var raw string
	if err := websocket.Message.Receive(c2, &raw); err != nil {
		t.Fatalf("receive typing.updated: %v", err)
	}
	var ev struct {
		Type    string `json:"type"`
		ActorID string `json:"actor_id"`
		Payload struct {
			UserID string `json:"user_id"`
			State  string `json:"state"`
		} `json:"payload"`
	}
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		t.Fatalf("unmarshal event: %v raw=%s", err, raw)
	}
	if ev.Type != "typing.updated" || ev.ActorID != "user-1" || ev.Payload.UserID != "user-1" || ev.Payload.State != "typing" {
		t.Fatalf("unexpected typing event: %+v raw=%s", ev, raw)
	}
}
