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
	hub     *Hub
	tokens  *auth.TokenManager
	members MembershipChecker
	livekit *LiveKitSigner
	voice   VoiceRepository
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
	ok, err := h.members.IsMember(c.Request.Context(), workspaceID, claims.UserID)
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
			return nil
		},
		Handler: func(conn *websocket.Conn) {
			client := h.hub.Register(workspaceID, claims.UserID, conn)
			h.hub.ServeClient(client)
		},
	}
	wsServer.ServeHTTP(c.Writer, c.Request)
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
	displayName := c.Query("display_name")
	if displayName == "" {
		displayName = auth.UserEmail(c)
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
	workspaceID := c.Param("workspaceId")
	userID := auth.UserID(c)
	if err := h.voice.EndActiveSessions(c.Request.Context(), workspaceID); err != nil {
		httputil.InternalError(c, "failed to end voice session")
		return
	}
	h.hub.Broadcast(workspaceID, "voice.session_ended", userID, gin.H{"workspace_id": workspaceID})
	httputil.JSON(c, http.StatusOK, gin.H{"ended": true})
}
