package realtime

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/gin-gonic/gin"
	"golang.org/x/net/websocket"
)

// MembershipChecker decouples realtime auth checks from workspace repository implementation.
type MembershipChecker interface {
	IsMember(ctx context.Context, workspaceID, userID string) (bool, error)
}

type Handler struct {
	hub               *Hub
	tokens            *auth.TokenManager
	members           MembershipChecker
	livekit           *LiveKitSigner
	voice             VoiceRepository
	allowedOrigins    []string
	activeUsers       auth.ActiveUserStore
	ticketStore       auth.EphemeralTicketStore
	displayNameLookup func(ctx context.Context, userID string) string
}

func NewHandler(hub *Hub, tokens *auth.TokenManager, members MembershipChecker, livekit *LiveKitSigner, voice VoiceRepository) *Handler {
	return &Handler{
		hub:     hub,
		tokens:  tokens,
		members: members,
		livekit: livekit,
		voice:   voice,
	}
}

// SetSecurityOptions configures WebSocket Origin checking, active-user checks, ephemeral WS tickets, and display-name lookup.
func (h *Handler) SetSecurityOptions(allowedOrigins []string, activeUsers auth.ActiveUserStore, tickets auth.EphemeralTicketStore) {
	h.allowedOrigins = append([]string(nil), allowedOrigins...)
	h.activeUsers = activeUsers
	h.ticketStore = tickets
	if tickets != nil {
		h.displayNameLookup = func(ctx context.Context, userID string) string {
			u, err := tickets.GetUserByID(ctx, userID)
			if err != nil {
				return ""
			}
			return strings.TrimSpace(u.DisplayName)
		}
	}
}

// RegisterWSRoute mounts the workspace WebSocket endpoint.
// Token can be passed via Authorization: Bearer <jwt> or ?token=<jwt> (required by browser WebSocket API).
func (h *Handler) RegisterWSRoute(rg *gin.RouterGroup) {
	rg.GET("/workspaces/:workspaceId/ws", h.handleWS)
}

func (h *Handler) RegisterVoiceRoutes(wsGroup *gin.RouterGroup) {
	wsGroup.GET("/ws/online", h.getOnlineUsers)
	wsGroup.GET("/voice/active", h.getActiveVoice)
	wsGroup.POST("/voice/token", h.issueVoiceToken)
	wsGroup.POST("/voice/leave", h.leaveVoiceSession)
	wsGroup.POST("/voice/end", h.endVoiceSession)
}

func (h *Handler) handleWS(c *gin.Context) {
	workspaceID := c.Param("workspaceId")
	userID := ""
	if h.ticketStore != nil {
		if ticket := strings.TrimSpace(c.Query("ticket")); ticket != "" {
			uid, err := h.ticketStore.ConsumeEphemeralTicket(c.Request.Context(), "ws", ticket)
			if err != nil {
				httputil.Unauthorized(c, "unauthenticated", "invalid or expired realtime ticket")
				return
			}
			userID = uid
		}
	}
	if userID == "" {
		tokenStr := strings.TrimSpace(c.Query("token"))
		if tokenStr == "" {
			raw := strings.TrimSpace(c.GetHeader("Authorization"))
			if strings.HasPrefix(strings.ToLower(raw), "bearer ") {
				tokenStr = strings.TrimSpace(raw[len("Bearer "):])
			}
		}
		claims, err := h.tokens.ParseAccessToken(tokenStr)
		if err != nil {
			httputil.Unauthorized(c, "unauthenticated", "invalid or missing access token")
			return
		}
		userID = claims.UserID
	}
	if h.activeUsers != nil {
		active, aErr := h.activeUsers.IsUserActive(c.Request.Context(), userID)
		if aErr != nil || !active {
			httputil.Unauthorized(c, "unauthenticated", "user account is inactive or deleted")
			return
		}
	}
	ok, err := h.members.IsMember(c.Request.Context(), workspaceID, userID)
	if err != nil {
		httputil.InternalError(c, "failed to verify workspace membership")
		return
	}
	if !ok {
		httputil.Forbidden(c, "forbidden", "not a member of this workspace")
		return
	}

	wsServer := websocket.Server{
		Handshake: func(cfg *websocket.Config, req *http.Request) error {
			return h.verifyWSOrigin(req.Header.Get("Origin"))
		},
		Handler: func(conn *websocket.Conn) {
			conn.MaxPayloadBytes = 4096
			client := h.hub.Register(workspaceID, userID, conn)
			h.hub.ServeClient(client)
		},
	}
	wsServer.ServeHTTP(c.Writer, c.Request)
}

func (h *Handler) verifyWSOrigin(origin string) error {
	if len(h.allowedOrigins) == 0 || origin == "" {
		return nil
	}
	for _, allowed := range h.allowedOrigins {
		allowed = strings.TrimSpace(allowed)
		if allowed == "*" || strings.EqualFold(allowed, origin) {
			return nil
		}
	}
	return errors.New("origin not allowed")
}

func (h *Handler) getOnlineUsers(c *gin.Context) {
	workspaceID := c.Param("workspaceId")
	online := h.hub.OnlineUserIDs(workspaceID)
	httputil.JSON(c, http.StatusOK, gin.H{
		"online_user_ids": online,
		"count":           len(online),
	})
}

func (h *Handler) getActiveVoice(c *gin.Context) {
	workspaceID := c.Param("workspaceId")
	session, participants, err := h.voice.GetActiveSession(c.Request.Context(), workspaceID)
	if err != nil {
		httputil.InternalError(c, "failed to fetch voice session")
		return
	}
	httputil.JSON(c, http.StatusOK, gin.H{
		"configured":   h.livekit.Configured(),
		"session":      session,
		"participants": participants,
	})
}

func (h *Handler) issueVoiceToken(c *gin.Context) {
	workspaceID := c.Param("workspaceId")
	userID := auth.UserID(c)
	displayName := ""
	if h.displayNameLookup != nil {
		displayName = h.displayNameLookup(c.Request.Context(), userID)
	}
	if displayName == "" {
		displayName = "Member"
	}

	roomName := WorkspaceRoomName(workspaceID)
	token, exp, err := h.livekit.MintRoomToken(userID, displayName, roomName, 2*time.Hour)
	if err != nil {
		if errors.Is(err, ErrLiveKitNotConfigured) {
			httputil.Error(c, http.StatusServiceUnavailable, "livekit_unconfigured", "LiveKit is not configured on the server", nil)
			return
		}
		httputil.InternalError(c, "failed to mint LiveKit token")
		return
	}

	session, participants, err := h.voice.JoinSession(c.Request.Context(), workspaceID, roomName, userID)
	if err != nil {
		httputil.InternalError(c, "failed to record voice session")
		return
	}

	h.hub.Broadcast(workspaceID, "voice.participant_joined", userID, gin.H{
		"session":      session,
		"participants": participants,
	})
	httputil.JSON(c, http.StatusOK, gin.H{
		"livekit_url":  h.livekit.URL(),
		"room_name":    roomName,
		"token":        token,
		"expires_at":   exp,
		"session":      session,
		"participants": participants,
	})
}

func (h *Handler) leaveVoiceSession(c *gin.Context) {
	workspaceID := c.Param("workspaceId")
	userID := auth.UserID(c)
	ended, participants, err := h.voice.LeaveSession(c.Request.Context(), workspaceID, userID)
	if err != nil {
		httputil.InternalError(c, "failed to leave voice session")
		return
	}
	h.hub.Broadcast(workspaceID, "voice.participant_left", userID, gin.H{
		"ended":        ended,
		"participants": participants,
	})
	if ended {
		h.hub.Broadcast(workspaceID, "voice.session_ended", userID, gin.H{"workspace_id": workspaceID})
	}
	httputil.JSON(c, http.StatusOK, gin.H{
		"left":         true,
		"ended":        ended,
		"participants": participants,
	})
}

func (h *Handler) endVoiceSession(c *gin.Context) {
	if role, _ := c.Get("workspace_role"); role != "owner" {
		httputil.Forbidden(c, "forbidden", "workspace owner permission required to end voice session")
		return
	}
	workspaceID := c.Param("workspaceId")
	userID := auth.UserID(c)
	if err := h.voice.EndActiveSessions(c.Request.Context(), workspaceID); err != nil {
		httputil.InternalError(c, "failed to end voice session")
		return
	}
	h.livekit.DeleteRoom(c.Request.Context(), workspaceID)
	h.hub.Broadcast(workspaceID, "voice.session_ended", userID, gin.H{"workspace_id": workspaceID})
	httputil.JSON(c, http.StatusOK, gin.H{"ended": true})
}
