package server

import (
	"context"
	"fmt"

	"github.com/0xMinomus/coora-backend/internal/notification"
	"github.com/0xMinomus/coora-backend/internal/task"
)

type taskNotificationHook struct {
	svc *notification.Service
}

// NewTaskNotificationHook bridges task lifecycle updates into notification/reminder side effects.
func NewTaskNotificationHook(svc *notification.Service) task.LifecycleHook {
	return &taskNotificationHook{svc: svc}
}

func (h *taskNotificationHook) OnTaskCompletedOrDeadlineChanged(ctx context.Context, workspaceID, taskID string) {
	if h.svc == nil {
		return
	}
	_ = h.svc.CancelTaskReminders(ctx, workspaceID, taskID)
}

func (h *taskNotificationHook) OnTaskAssigned(ctx context.Context, t task.Task, actorID string) {
	if h.svc == nil || t.AssigneeID == nil || *t.AssigneeID == "" || *t.AssigneeID == actorID {
		return
	}
	tid := t.ID
	_, _ = h.svc.Notify(ctx, notification.CreateInput{
		WorkspaceID: t.WorkspaceID,
		UserID:      *t.AssigneeID,
		TaskID:      &tid,
		Kind:        notification.KindTaskAssigned,
		Title:       "Assigned to task: " + t.Title,
		Body:        fmt.Sprintf("You were assigned to %q", t.Title),
		DedupKey:    fmt.Sprintf("task_assigned:%s:%s:v%d", t.ID, *t.AssigneeID, t.Version),
	})
}
