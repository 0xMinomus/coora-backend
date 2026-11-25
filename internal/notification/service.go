package notification

import (
	"context"
	"fmt"
	"time"
)

type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) Notify(ctx context.Context, in CreateInput) (bool, error) {
	return s.repo.CreateIdempotent(ctx, in)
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

		created, err := s.repo.CreateIdempotent(ctx, CreateInput{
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

		created, err := s.repo.CreateIdempotent(ctx, in)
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
