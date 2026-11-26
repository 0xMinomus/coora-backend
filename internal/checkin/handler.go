package checkin

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/0xMinomus/coora-backend/internal/notification"
	"github.com/0xMinomus/coora-backend/internal/realtime"
	"github.com/0xMinomus/coora-backend/internal/workspace"
	"github.com/gin-gonic/gin"
)

type Notifier interface {
	Notify(ctx context.Context, in notification.CreateInput) (bool, error)
}

type Handler struct {
	repo        Repository
	notifier    Notifier
	broadcaster realtime.Broadcaster
}

func NewHandler(repo Repository, notifier Notifier, broadcaster realtime.Broadcaster) *Handler {
	return &Handler{repo: repo, notifier: notifier, broadcaster: broadcaster}
}

func (h *Handler) RegisterRoutes(wsGroup *gin.RouterGroup) {
	wsGroup.GET("/tasks/:taskId/checkins", h.listByTask)
	wsGroup.POST("/tasks/:taskId/checkins", h.createCheckin)
	wsGroup.GET("/checkins/blockers", h.listBlockers)
	wsGroup.PATCH("/checkins/:checkinId", workspace.RequireOwner(), h.followUp)
}

func (h *Handler) listByTask(c *gin.Context) {
	taskID := c.Param("taskId")
	if !httputil.RequireUUID(c, taskID, "taskId") {
		return
	}
	list, err := h.repo.ListByTask(c.Request.Context(), c.Param("workspaceId"), taskID)
	if err != nil {
		httputil.InternalError(c, "failed to list task check-ins")
		return
	}
	httputil.JSON(c, http.StatusOK, list)
}

func (h *Handler) listBlockers(c *gin.Context) {
	status := strings.TrimSpace(c.Query("status"))
	if status != "" && status != "all" && status != "none" && status != "open" && status != "acknowledged" && status != "resolved" {
		httputil.BadRequest(c, "validation_error", "status must be all, none, open, acknowledged, or resolved")
		return
	}
	list, err := h.repo.ListBlockers(c.Request.Context(), c.Param("workspaceId"), status)
	if err != nil {
		httputil.InternalError(c, "failed to list blockers")
		return
	}
	httputil.JSON(c, http.StatusOK, list)
}

func (h *Handler) createCheckin(c *gin.Context) {
	var req struct {
		ProgressPercent int    `json:"progress_percent"`
		Note            string `json:"note"`
		HasBlocker      bool   `json:"has_blocker"`
		BlockerText     string `json:"blocker_text"`
		NeedsHelp       bool   `json:"needs_help"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httputil.BadRequest(c, "validation_error", "invalid JSON payload")
		return
	}
	if req.ProgressPercent < 0 || req.ProgressPercent > 100 {
		httputil.BadRequest(c, "validation_error", ErrInvalidProgress.Error())
		return
	}
	if req.HasBlocker && strings.TrimSpace(req.BlockerText) == "" {
		httputil.BadRequest(c, "validation_error", "blocker_text is required when has_blocker is true")
		return
	}

	wsID := c.Param("workspaceId")
	taskID := c.Param("taskId")
	if !httputil.RequireUUID(c, taskID, "taskId") {
		return
	}
	authorID := auth.UserID(c)

	taskSummary, err := h.repo.GetTaskSummary(c.Request.Context(), wsID, taskID)
	if err != nil {
		if errors.Is(err, ErrTaskNotFound) {
			httputil.NotFound(c, "not_found", err.Error())
			return
		}
		httputil.InternalError(c, "failed to verify task")
		return
	}

	blockerStatus := "none"
	if req.HasBlocker || req.NeedsHelp {
		blockerStatus = "open"
	}

	created, err := h.repo.Create(c.Request.Context(), CreateInput{
		WorkspaceID:     wsID,
		TaskID:          taskID,
		AuthorID:        authorID,
		ProgressPercent: req.ProgressPercent,
		Note:            req.Note,
		HasBlocker:      req.HasBlocker,
		BlockerText:     req.BlockerText,
		NeedsHelp:       req.NeedsHelp,
		BlockerStatus:   blockerStatus,
	})
	if err != nil {
		httputil.InternalError(c, "failed to create check-in")
		return
	}

	if h.notifier != nil && blockerStatus == "open" && taskSummary.CreatedBy != "" && taskSummary.CreatedBy != authorID {
		_, _ = h.notifier.Notify(c.Request.Context(), notification.CreateInput{
			WorkspaceID: wsID,
			UserID:      taskSummary.CreatedBy,
			TaskID:      &taskID,
			Kind:        notification.KindBlockerReported,
			Title:       "Blocker reported on: " + taskSummary.Title,
			Body:        created.BlockerText,
			DedupKey:    "blocker_reported:" + created.ID,
		})
	}
	if h.broadcaster != nil {
		h.broadcaster.Broadcast(wsID, "task.checkin_created", authorID, created)
	}
	httputil.JSON(c, http.StatusCreated, created)
}

func (h *Handler) followUp(c *gin.Context) {
	checkinID := c.Param("checkinId")
	if !httputil.RequireUUID(c, checkinID, "checkinId") {
		return
	}
	var req struct {
		BlockerStatus   string  `json:"blocker_status"`
		CoordinatorNote *string `json:"coordinator_note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httputil.BadRequest(c, "validation_error", "invalid JSON payload")
		return
	}
	req.BlockerStatus = strings.TrimSpace(req.BlockerStatus)
	if req.BlockerStatus != "" && req.BlockerStatus != "none" && req.BlockerStatus != "open" && req.BlockerStatus != "acknowledged" && req.BlockerStatus != "resolved" {
		httputil.BadRequest(c, "validation_error", ErrInvalidBlockerState.Error())
		return
	}
	if req.BlockerStatus == "" && req.CoordinatorNote == nil {
		httputil.BadRequest(c, "validation_error", "blocker_status or coordinator_note is required")
		return
	}

	wsID := c.Param("workspaceId")
	coordinatorID := auth.UserID(c)
	updated, err := h.repo.FollowUp(c.Request.Context(), wsID, checkinID, coordinatorID, req.BlockerStatus, req.CoordinatorNote)
	if err != nil {
		if errors.Is(err, ErrCheckinNotFound) {
			httputil.NotFound(c, "not_found", err.Error())
			return
		}
		httputil.InternalError(c, "failed to update blocker check-in")
		return
	}

	if h.notifier != nil && req.BlockerStatus == "resolved" && updated.AuthorID != coordinatorID {
		tid := updated.TaskID
		_, _ = h.notifier.Notify(c.Request.Context(), notification.CreateInput{
			WorkspaceID: wsID,
			UserID:      updated.AuthorID,
			TaskID:      &tid,
			Kind:        notification.KindBlockerResolved,
			Title:       "Blocker resolved: " + updated.TaskTitle,
			Body:        updated.CoordinatorNote,
			DedupKey:    "blocker_resolved:" + updated.ID + ":" + strconv.FormatInt(updated.UpdatedAt.UnixNano(), 10),
		})
	}
	if h.broadcaster != nil {
		h.broadcaster.Broadcast(wsID, "task.checkin_updated", coordinatorID, updated)
	}
	httputil.JSON(c, http.StatusOK, updated)
}
