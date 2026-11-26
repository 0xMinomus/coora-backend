package realtime

import (
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/net/websocket"
)

// Event represents a versioned real-time event broadcast to a workspace room.
type Event struct {
	EventID     string    `json:"event_id"`
	Type        string    `json:"type"`
	WorkspaceID string    `json:"workspace_id"`
	ActorID     string    `json:"actor_id,omitempty"`
	Payload     any       `json:"payload"`
	Timestamp   time.Time `json:"timestamp"`
}

// Broadcaster allows domain handlers to emit real-time events without tight coupling.
type Broadcaster interface {
	Broadcast(workspaceID, eventType, actorID string, payload any)
}

type client struct {
	workspaceID     string
	userID          string
	conn            *websocket.Conn
	send            chan []byte
	sendMu          sync.Mutex
	closed          bool
	typingMu        sync.Mutex
	lastTypingState string
	lastTypingAt    time.Time
}

func (c *client) trySend(data []byte) {
	c.sendMu.Lock()
	if !c.closed {
		select {
		case c.send <- data:
		default:
			// Drop slow client message rather than blocking workspace broadcast.
		}
	}
	c.sendMu.Unlock()
}

func (c *client) closeSend() {
	c.sendMu.Lock()
	if !c.closed {
		c.closed = true
		close(c.send)
	}
	c.sendMu.Unlock()
}

// Hub manages workspace-scoped WebSocket connections.
type Hub struct {
	mu         sync.RWMutex
	workspaces map[string]map[*client]struct{}
}

func NewHub() *Hub {
	return &Hub{
		workspaces: make(map[string]map[*client]struct{}),
	}
}

func (h *Hub) Register(workspaceID, userID string, conn *websocket.Conn) *client {
	c := &client{
		workspaceID: workspaceID,
		userID:      userID,
		conn:        conn,
		send:        make(chan []byte, 64),
	}
	h.mu.Lock()
	if h.workspaces[workspaceID] == nil {
		h.workspaces[workspaceID] = make(map[*client]struct{})
	}
	wasOnline := h.hasUserLocked(workspaceID, userID)
	h.workspaces[workspaceID][c] = struct{}{}
	online := h.onlineUsersLocked(workspaceID)
	h.mu.Unlock()

	if conn != nil {
		welcome, err := json.Marshal(Event{
			EventID:     uuid.NewString(),
			Type:        "ws.connected",
			WorkspaceID: workspaceID,
			ActorID:     userID,
			Payload:     map[string]any{"online_user_ids": online},
			Timestamp:   time.Now().UTC(),
		})
		if err == nil {
			c.trySend(welcome)
		}
	}

	if !wasOnline {
		h.Broadcast(workspaceID, "presence.updated", userID, map[string]any{
			"online_user_ids": online,
		})
	}
	return c
}

func (h *Hub) Unregister(c *client) {
	h.mu.Lock()
	removed := false
	var online []string
	var stillOnline bool
	if peers, ok := h.workspaces[c.workspaceID]; ok {
		if _, exists := peers[c]; exists {
			delete(peers, c)
			removed = true
			if len(peers) == 0 {
				delete(h.workspaces, c.workspaceID)
			} else {
				stillOnline = h.hasUserLocked(c.workspaceID, c.userID)
				online = h.onlineUsersLocked(c.workspaceID)
			}
		}
	}
	h.mu.Unlock()

	if removed {
		c.closeSend()
		if !stillOnline && len(online) > 0 {
			h.Broadcast(c.workspaceID, "presence.updated", c.userID, map[string]any{
				"online_user_ids": online,
			})
		}
	}
}

func (h *Hub) Broadcast(workspaceID, eventType, actorID string, payload any) {
	ev := Event{
		EventID:     uuid.NewString(),
		Type:        eventType,
		WorkspaceID: workspaceID,
		ActorID:     actorID,
		Payload:     payload,
		Timestamp:   time.Now().UTC(),
	}
	data, err := json.Marshal(ev)
	if err != nil {
		return
	}

	h.mu.RLock()
	peers := h.workspaces[workspaceID]
	targets := make([]*client, 0, len(peers))
	for c := range peers {
		targets = append(targets, c)
	}
	h.mu.RUnlock()

	for _, c := range targets {
		c.trySend(data)
	}
}

func (h *Hub) OnlineUserIDs(workspaceID string) []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.onlineUsersLocked(workspaceID)
}

func (h *Hub) hasUserLocked(workspaceID, userID string) bool {
	for c := range h.workspaces[workspaceID] {
		if c.userID == userID {
			return true
		}
	}
	return false
}

func (h *Hub) onlineUsersLocked(workspaceID string) []string {
	seen := make(map[string]struct{})
	for c := range h.workspaces[workspaceID] {
		seen[c.userID] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for uid := range seen {
		out = append(out, uid)
	}
	sort.Strings(out)
	return out
}

func (h *Hub) evictClients(targets []*client) {
	for _, c := range targets {
		h.Unregister(c)
		if c.conn != nil {
			_ = c.conn.Close()
		}
	}
}

// EvictUser disconnects all live WebSocket sessions for a user inside a workspace (BE-03).
func (h *Hub) EvictUser(workspaceID, userID string) {
	h.mu.RLock()
	var targets []*client
	for c := range h.workspaces[workspaceID] {
		if c.userID == userID {
			targets = append(targets, c)
		}
	}
	h.mu.RUnlock()
	h.evictClients(targets)
}

// EvictWorkspace disconnects all live WebSocket sessions in a workspace.
func (h *Hub) EvictWorkspace(workspaceID string) {
	h.mu.RLock()
	var targets []*client
	for c := range h.workspaces[workspaceID] {
		targets = append(targets, c)
	}
	h.mu.RUnlock()
	h.evictClients(targets)
}

// EvictAllForUser disconnects all live WebSocket sessions for a deleted user across all workspaces.
func (h *Hub) EvictAllForUser(userID string) {
	h.mu.RLock()
	var targets []*client
	for _, peers := range h.workspaces {
		for c := range peers {
			if c.userID == userID {
				targets = append(targets, c)
			}
		}
	}
	h.mu.RUnlock()
	h.evictClients(targets)
}

func (h *Hub) ServeClient(c *client) {
	defer func() {
		h.Unregister(c)
		_ = c.conn.Close()
	}()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for msg := range c.send {
			if err := websocket.Message.Send(c.conn, string(msg)); err != nil {
				_ = c.conn.Close()
				return
			}
		}
	}()

	// Read loop handles client pings, typing/recording indicators, or disconnects.
	for {
		var incoming string
		if err := websocket.Message.Receive(c.conn, &incoming); err != nil {
			break
		}
		if incoming == "ping" {
			pong, _ := json.Marshal(map[string]any{
				"type":      "pong",
				"timestamp": time.Now().UTC(),
			})
			c.trySend(pong)
			continue
		}
		h.handleIncomingFrame(c, incoming)
	}
	<-done
}

type incomingWSMessage struct {
	Type    string `json:"type"`
	Payload struct {
		State   string `json:"state"`
		Channel string `json:"channel"`
	} `json:"payload"`
}

func (h *Hub) handleIncomingFrame(c *client, raw string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return
	}
	var msg incomingWSMessage
	if err := json.Unmarshal([]byte(trimmed), &msg); err != nil {
		return
	}
	switch msg.Type {
	case "ping":
		pong, _ := json.Marshal(map[string]any{
			"type":      "pong",
			"timestamp": time.Now().UTC(),
		})
		c.trySend(pong)
	case "typing.update":
		state := strings.ToLower(strings.TrimSpace(msg.Payload.State))
		if state != "typing" && state != "recording" && state != "idle" {
			return
		}
		channel := strings.TrimSpace(msg.Payload.Channel)
		if utf8.RuneCountInString(channel) > 64 {
			channel = ""
		}

		now := time.Now()
		c.typingMu.Lock()
		throttled := state != "idle" && c.lastTypingState == state && now.Sub(c.lastTypingAt) < time.Second
		if !throttled {
			c.lastTypingState = state
			c.lastTypingAt = now
		}
		c.typingMu.Unlock()
		if throttled {
			return
		}

		payload := map[string]any{
			"user_id": c.userID,
			"state":   state,
		}
		if channel != "" {
			payload["channel"] = channel
		}
		h.Broadcast(c.workspaceID, "typing.updated", c.userID, payload)
	}
}
