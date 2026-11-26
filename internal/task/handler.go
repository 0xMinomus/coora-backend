package task

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/0xMinomus/coora-backend/internal/auth"
	"github.com/0xMinomus/coora-backend/internal/httputil"
	"github.com/0xMinomus/coora-backend/internal/realtime"
	"github.com/gin-gonic/gin"
)

// LifecycleHook reacts to task status/deadline/assignee changes (e.g., cancelling reminders or notifying assignees).
type LifecycleHook interface {
	OnTaskCompletedOrDeadlineChanged(ctx context.Context, workspaceID, taskID string)
	OnTaskAssigned(ctx context.Context, t Task, actorID string)
}

type Handler struct {
	repo        Repository
	broadcaster realtime.Broadcaster
	hook        LifecycleHook
}

func NewHandler(repo Repository, broadcaster realtime.Broadcaster) *Handler {
	return &Handler{repo: repo, broadcaster: broadcaster}
}

func NewHandlerWithHook(repo Repository, broadcaster realtime.Broadcaster, hook LifecycleHook) *Handler {
	return &Handler{repo: repo, broadcaster: broadcaster, hook: hook}
}

func (h *Handler) RegisterRoutes(wsGroup *gin.RouterGroup) {
	wsGroup.GET("/tasks", h.listTasks)
	wsGroup.POST("/tasks", h.createTask)
	wsGroup.GET("/tasks/:taskId", h.getTask)
	wsGroup.PATCH("/tasks/:taskId", h.updateTask)
	wsGroup.DELETE("/tasks/:taskId", h.deleteTask)
}

func (h *Handler) listTasks(c *gin.Context) {
	statusFilter := strings.TrimSpace(c.Query("status"))
	if statusFilter != "" && !IsValidStatus(statusFilter) {
		httputil.BadRequest(c, "validation_error", ErrInvalidStatus.Error())
		return
	}
	assigneeFilter := strings.TrimSpace(c.Query("assignee_id"))
	if assigneeFilter == "me" {
		assigneeFilter = auth.UserID(c)
	} else if assigneeFilter != "" && !httputil.RequireUUID(c, assigneeFilter, "assignee_id") {
		return
	}
	tasks, err := h.repo.List(c.Request.Context(), c.Param("workspaceId"), statusFilter, assigneeFilter)
	if err != nil {
		httputil.InternalError(c, "failed to list tasks")
		return
	}
	httputil.JSON(c, http.StatusOK, tasks)
}

func (h *Handler) getTask(c *gin.Context) {
	taskID := c.Param("taskId")
	if !httputil.RequireUUID(c, taskID, "taskId") {
		return
	}
	t, err := h.repo.Get(c.Request.Context(), c.Param("workspaceId"), taskID)
	if err != nil {
		if errors.Is(err, ErrTaskNotFound) {
			httputil.NotFound(c, "not_found", "task not found")
			return
		}
		httputil.InternalError(c, "failed to get task")
		return
	}
	httputil.JSON(c, http.StatusOK, t)
}

func (h *Handler) createTask(c *gin.Context) {
	var req struct {
		Title       string     `json:"title"`
		Description string     `json:"description"`
		Status      string     `json:"status"`
		Priority    string     `json:"priority"`
		Position    int        `json:"position"`
		Labels      []string   `json:"labels"`
		AssigneeID  *string    `json:"assignee_id"`
		DueAt       *time.Time `json:"due_at"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httputil.BadRequest(c, "validation_error", "invalid JSON payload")
		return
	}
	if strings.TrimSpace(req.Title) == "" || utf8.RuneCountInString(strings.TrimSpace(req.Title)) > 200 {
		httputil.BadRequest(c, "validation_error", "title must be 1..200 characters")
		return
	}
	if utf8.RuneCountInString(strings.TrimSpace(req.Description)) > 10000 {
		httputil.BadRequest(c, "validation_error", "description exceeds 10000 characters")
		return
	}
	if len(req.Labels) > 20 {
		httputil.BadRequest(c, "validation_error", "too many labels (max 20)")
		return
	}
	if req.Status == "" {
		req.Status = StatusNotStarted
	}
	if !IsValidStatus(req.Status) {
		httputil.BadRequest(c, "validation_error", ErrInvalidStatus.Error())
		return
	}
	if req.Priority == "" {
		req.Priority = "medium"
	}
	if !IsValidPriority(req.Priority) {
		httputil.BadRequest(c, "validation_error", ErrInvalidPriority.Error())
		return
	}

	wsID := c.Param("workspaceId")
	if req.AssigneeID != nil && *req.AssigneeID != "" {
		if !httputil.RequireUUID(c, *req.AssigneeID, "assignee_id") {
			return
		}
		ok, err := h.repo.IsWorkspaceMember(c.Request.Context(), wsID, *req.AssigneeID)
		if err != nil {
			httputil.InternalError(c, "failed to validate assignee")
			return
		}
		if !ok {
			httputil.BadRequest(c, "validation_error", ErrAssigneeNotInSpace.Error())
			return
		}
	} else {
		req.AssigneeID = nil
	}

	created, err := h.repo.Create(c.Request.Context(), CreateInput{
		WorkspaceID: wsID,
		Title:       req.Title,
		Description: req.Description,
		Status:      req.Status,
		Priority:    req.Priority,
		Position:    req.Position,
		Labels:      req.Labels,
		AssigneeID:  req.AssigneeID,
		DueAt:       req.DueAt,
		CreatedBy:   auth.UserID(c),
	})
	if err != nil {
		httputil.InternalError(c, "failed to create task")
		return
	}

	if h.hook != nil {
		h.hook.OnTaskAssigned(c.Request.Context(), created, auth.UserID(c))
	}
	if h.broadcaster != nil {
		h.broadcaster.Broadcast(wsID, "task.created", auth.UserID(c), created)
	}
	httputil.JSON(c, http.StatusCreated, created)
}

func (h *Handler) updateTask(c *gin.Context) {
	var req struct {
		Title         *string    `json:"title"`
		Description   *string    `json:"description"`
		Status        *string    `json:"status"`
		Priority      *string    `json:"priority"`
		Position      *int       `json:"position"`
		Labels        []string   `json:"labels"`
		AssigneeID    *string    `json:"assignee_id"`
		ClearAssignee bool       `json:"clear_assignee"`
		DueAt         *time.Time `json:"due_at"`
		ClearDueAt    bool       `json:"clear_due_at"`
		Version       *int       `json:"version"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httputil.BadRequest(c, "validation_error", "invalid JSON payload")
		return
	}
	if req.Title != nil && (strings.TrimSpace(*req.Title) == "" || utf8.RuneCountInString(strings.TrimSpace(*req.Title)) > 200) {
		httputil.BadRequest(c, "validation_error", "title must be 1..200 characters")
		return
	}
	if req.Description != nil && utf8.RuneCountInString(strings.TrimSpace(*req.Description)) > 10000 {
		httputil.BadRequest(c, "validation_error", "description exceeds 10000 characters")
		return
	}
	if len(req.Labels) > 20 {
		httputil.BadRequest(c, "validation_error", "too many labels (max 20)")
		return
	}
	if req.Status != nil && !IsValidStatus(*req.Status) {
		httputil.BadRequest(c, "validation_error", ErrInvalidStatus.Error())
		return
	}
	if req.Priority != nil && !IsValidPriority(*req.Priority) {
		httputil.BadRequest(c, "validation_error", ErrInvalidPriority.Error())
		return
	}

	wsID := c.Param("workspaceId")
	taskID := c.Param("taskId")
	if !httputil.RequireUUID(c, taskID, "taskId") {
		return
	}
	var prevAssigneeID *string
	if !req.ClearAssignee && req.AssigneeID != nil && *req.AssigneeID != "" {
		if !httputil.RequireUUID(c, *req.AssigneeID, "assignee_id") {
			return
		}
		if curTask, gErr := h.repo.Get(c.Request.Context(), wsID, taskID); gErr == nil {
			prevAssigneeID = curTask.AssigneeID
		}
		ok, err := h.repo.IsWorkspaceMember(c.Request.Context(), wsID, *req.AssigneeID)
		if err != nil {
			httputil.InternalError(c, "failed to validate assignee")
			return
		}
		if !ok {
			httputil.BadRequest(c, "validation_error", ErrAssigneeNotInSpace.Error())
			return
		}
	}

	updated, err := h.repo.Update(c.Request.Context(), wsID, taskID, UpdateInput{
		Title:       req.Title,
		Description: req.Description,
		Status:      req.Status,
		Priority:    req.Priority,
		Position:    req.Position,
		Labels:      req.Labels,
		AssigneeID:  req.AssigneeID,
		ClearAssign: req.ClearAssignee,
		DueAt:       req.DueAt,
		ClearDueAt:  req.ClearDueAt,
		Version:     req.Version,
	})
	if err != nil {
		switch {
		case errors.Is(err, ErrTaskNotFound):
			httputil.NotFound(c, "not_found", "task not found")
		case errors.Is(err, ErrVersionConflict):
			httputil.Conflict(c, "version_conflict", err.Error())
		default:
			httputil.InternalError(c, "failed to update task")
		}
		return
	}

	if h.hook != nil {
		if updated.Status == StatusCompleted || req.DueAt != nil || req.ClearDueAt {
			h.hook.OnTaskCompletedOrDeadlineChanged(c.Request.Context(), wsID, updated.ID)
		}
		if !req.ClearAssignee && req.AssigneeID != nil && *req.AssigneeID != "" {
			if prevAssigneeID == nil || *prevAssigneeID != *req.AssigneeID {
				h.hook.OnTaskAssigned(c.Request.Context(), updated, auth.UserID(c))
			}
		}
	}
	if h.broadcaster != nil {
		h.broadcaster.Broadcast(wsID, "task.updated", auth.UserID(c), updated)
	}
	httputil.JSON(c, http.StatusOK, updated)
}

func (h *Handler) deleteTask(c *gin.Context) {
	wsID := c.Param("workspaceId")
	taskID := c.Param("taskId")
	if !httputil.RequireUUID(c, taskID, "taskId") {
		return
	}
	if err := h.repo.Delete(c.Request.Context(), wsID, taskID); err != nil {
		if errors.Is(err, ErrTaskNotFound) {
			httputil.NotFound(c, "not_found", "task not found")
			return
		}
		httputil.InternalError(c, "failed to delete task")
		return
	}
	if h.broadcaster != nil {
		h.broadcaster.Broadcast(wsID, "task.deleted", auth.UserID(c), gin.H{"id": taskID})
	}
	httputil.JSON(c, http.StatusOK, gin.H{"deleted": true})
}
