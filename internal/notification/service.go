package notification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/0xMinomus/coora-backend/internal/realtime"
	"github.com/0xMinomus/coora-backend/internal/webpush"
)

type Service struct {
	repo        Repository
	broadcaster realtime.Broadcaster
	push        *webpush.Client
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

// SetRealtimeAndPush wires WebSocket live notifications and RFC 8291/8292 Web Push taskbar notifications.
func (s *Service) SetRealtimeAndPush(broadcaster realtime.Broadcaster, push *webpush.Client) {
	s.broadcaster = broadcaster
	s.push = push
}

func (s *Service) Notify(ctx context.Context, in CreateInput) (bool, error) {
	created, err := s.repo.CreateIdempotent(ctx, in)
	if err != nil || !created {
		return created, err
	}
	if s.broadcaster != nil && in.WorkspaceID != "" {
		s.broadcaster.Broadcast(in.WorkspaceID, "notification.created", in.UserID, map[string]any{
			"target_user_id": in.UserID,
			"workspace_id":   in.WorkspaceID,
			"task_id":        in.TaskID,
			"schedule_id":    in.ScheduleID,
			"kind":           in.Kind,
			"title":          in.Title,
			"body":           in.Body,
			"dedup_key":      in.DedupKey,
		})
	}
	if s.push != nil && in.UserID != "" {
		s.dispatchPushAsync(in.UserID, map[string]any{
			"title":        in.Title,
			"body":         in.Body,
			"kind":         in.Kind,
			"workspace_id": in.WorkspaceID,
			"task_id":      in.TaskID,
			"schedule_id":  in.ScheduleID,
			"url":          "/workspaces/" + in.WorkspaceID,
			"tag":          in.DedupKey,
		})
	}
	return true, nil
}

// NotifyWorkspaceChat sends Web Push taskbar notifications to workspace teammates when a new chat message arrives.
func (s *Service) NotifyWorkspaceChat(ctx context.Context, workspaceID, senderID, senderName, channel, preview string) {
	if s.push == nil || workspaceID == "" || senderID == "" {
		return
	}
	recipients, err := s.repo.ListWorkspaceOtherMemberIDs(ctx, workspaceID, senderID)
	if err != nil || len(recipients) == 0 {
		return
	}
	title := senderName
	if strings.TrimSpace(title) == "" {
		title = "New workspace message"
	}
	if channel != "" {
		title += " (#" + channel + ")"
	}
	payload := map[string]any{
		"title":        title,
		"body":         preview,
		"kind":         KindChatMessage,
		"workspace_id": workspaceID,
		"url":          "/workspaces/" + workspaceID,
		"tag":          "chat:" + workspaceID,
	}
	for _, uid := range recipients {
		s.dispatchPushAsync(uid, payload)
	}
}

func (s *Service) VAPIDPublicKey() string {
	if s.push == nil {
		return ""
	}
	return s.push.PublicKey()
}

func (s *Service) UpsertPushSubscription(ctx context.Context, userID, endpoint, p256dh, authSecret, userAgent string) error {
	return s.repo.UpsertPushSubscription(ctx, userID, endpoint, p256dh, authSecret, userAgent)
}

func (s *Service) DeletePushSubscription(ctx context.Context, userID, endpoint string) error {
	return s.repo.DeletePushSubscription(ctx, userID, endpoint)
}

func (s *Service) SendTestPush(ctx context.Context, userID string) (int, error) {
	if s.push == nil {
		return 0, errors.New("web push is not configured")
	}
	subs, err := s.repo.ListUserPushSubscriptions(ctx, userID)
	if err != nil {
		return 0, err
	}
	payload, _ := json.Marshal(map[string]any{
		"title": "Coora Notifications Active",
		"body":  "Desktop & taskbar notifications are working on this device.",
		"kind":  "test",
		"url":   "/",
		"tag":   "coora-test",
	})
	sent := 0
	for _, sub := range subs {
		err := s.push.Send(ctx, sub, payload)
		if errors.Is(err, webpush.ErrSubscriptionGone) {
			_ = s.repo.DeletePushSubscription(ctx, userID, sub.Endpoint)
			continue
		}
		if err == nil {
			sent++
		}
	}
	return sent, nil
}

func (s *Service) dispatchPushAsync(userID string, data map[string]any) {
	body, err := json.Marshal(data)
	if err != nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		subs, err := s.repo.ListUserPushSubscriptions(ctx, userID)
		if err != nil || len(subs) == 0 {
			return
		}
		for _, sub := range subs {
			if err := s.push.Send(ctx, sub, body); errors.Is(err, webpush.ErrSubscriptionGone) {
				_ = s.repo.DeletePushSubscription(ctx, userID, sub.Endpoint)
			}
		}
	}()
}

func (s *Service) CancelTaskReminders(ctx context.Context, workspaceID, taskID string) error {
	return s.repo.CancelTaskReminders(ctx, workspaceID, taskID)
}

func (s *Service) ListForUser(ctx context.Context, userID, workspaceID string, unreadOnly bool, limit int) ([]Notification, int64, error) {
	return s.repo.ListForUser(ctx, userID, workspaceID, unreadOnly, limit)
}

func (s *Service) MarkRead(ctx context.Context, userID, notificationID string) (Notification, error) {
	return s.repo.MarkRead(ctx, userID, notificationID)
}

func (s *Service) MarkAllRead(ctx context.Context, userID, workspaceID string) (int64, error) {
	return s.repo.MarkAllRead(ctx, userID, workspaceID)
}

// ProcessDeadlines scans non-completed tasks due within upcomingWindow (or already overdue)
// and pending reminders, creating idempotent notifications without duplicating on retries.
func (s *Service) ProcessDeadlines(ctx context.Context, workspaceID string, now time.Time, upcomingWindow time.Duration) (ProcessSummary, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if upcomingWindow <= 0 {
		upcomingWindow = 24 * time.Hour
	}

	summary := ProcessSummary{ProcessedAt: now.UTC()}

	tasks, err := s.repo.ListDueTasks(ctx, workspaceID, now.Add(upcomingWindow))
	if err != nil {
		return summary, err
	}
	summary.TasksEvaluated = len(tasks)

	for _, t := range tasks {
		if t.Status == "completed" {
			continue
		}
		recipient := t.CreatedBy
		if t.AssigneeID != nil && *t.AssigneeID != "" {
			recipient = *t.AssigneeID
		}
		dueUnix := t.DueAt.UTC().Unix()
		taskID := t.ID

		var kind, title, body, dedup string
		if !t.DueAt.After(now) {
			kind = KindDeadlineOverdue
			title = "Task overdue: " + t.Title
			body = fmt.Sprintf("Deadline passed at %s", t.DueAt.UTC().Format(time.RFC3339))
			dedup = fmt.Sprintf("task:%s:overdue:%d", t.ID, dueUnix)
		} else {
			kind = KindDeadlineUpcoming
			title = "Deadline approaching: " + t.Title
			body = fmt.Sprintf("Due at %s", t.DueAt.UTC().Format(time.RFC3339))
			dedup = fmt.Sprintf("task:%s:upcoming:%d", t.ID, dueUnix)
		}

		created, err := s.Notify(ctx, CreateInput{
			WorkspaceID: t.WorkspaceID,
			UserID:      recipient,
			TaskID:      &taskID,
			Kind:        kind,
			Title:       title,
			Body:        body,
			DedupKey:    dedup,
		})
		if err != nil {
			return summary, err
		}
		if created {
			summary.NotificationsCreated++
		} else {
			summary.DuplicatesSkipped++
		}
	}

	reminders, err := s.repo.ListDueReminders(ctx, workspaceID, now)
	if err != nil {
		return summary, err
	}
	summary.RemindersEvaluated = len(reminders)

	for _, rm := range reminders {
		if rm.TargetType == "task" && rm.TaskStatus == "completed" {
			_ = s.repo.CancelTaskReminders(ctx, rm.WorkspaceID, rm.TargetID)
			continue
		}
		if rm.OwnerUserID == "" {
			continue
		}
		in := CreateInput{
			WorkspaceID: rm.WorkspaceID,
			UserID:      rm.OwnerUserID,
			Kind:        KindReminder,
			Title:       "Reminder: " + rm.Title,
			Body:        fmt.Sprintf("Scheduled reminder for %s", rm.RemindAt.UTC().Format(time.RFC3339)),
			DedupKey:    "reminder:" + rm.ID,
		}
		if rm.TargetType == "task" {
			tid := rm.TargetID
			in.TaskID = &tid
		} else if rm.TargetType == "schedule" {
			sid := rm.TargetID
			in.ScheduleID = &sid
		}

		created, err := s.Notify(ctx, in)
		if err != nil {
			return summary, err
		}
		if err := s.repo.MarkReminderSent(ctx, rm.ID); err != nil {
			return summary, err
		}
		if created {
			summary.NotificationsCreated++
		} else {
			summary.DuplicatesSkipped++
		}
	}

	return summary, nil
}
