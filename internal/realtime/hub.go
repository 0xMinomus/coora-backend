package realtime

import (
	"encoding/json"
	"sync"
	"time"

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
	workspaceID string
	userID      string
	conn        *websocket.Conn
	send        chan []byte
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
	h.workspaces[workspaceID][c] = struct{}{}
	h.mu.Unlock()
	return c
}

func (h *Hub) Unregister(c *client) {
	h.mu.Lock()
	if peers, ok := h.workspaces[c.workspaceID]; ok {
		if _, exists := peers[c]; exists {
			delete(peers, c)
			close(c.send)
			if len(peers) == 0 {
				delete(h.workspaces, c.workspaceID)
			}
		}
	}
	h.mu.Unlock()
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
		select {
		case c.send <- data:
		default:
			// Drop slow client message rather than blocking workspace broadcast.
		}
	}
}

func (h *Hub) ConnectionCount(workspaceID string) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.workspaces[workspaceID])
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
				return
			}
		}
	}()

	// Read loop handles client pings or disconnects.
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
			select {
			case c.send <- pong:
			default:
			}
		}
	}
	<-done
}
