package home

import (
	"context"
	"time"

	"gorm.io/gorm"
)

type Repository interface {
	GetSummary(ctx context.Context, userID string, includeCompleted bool) (Summary, error)
}

type GormRepository struct {
	db *gorm.DB
}

func NewGormRepository(db *gorm.DB) *GormRepository {
	return &GormRepository{db: db}
}

func (r *GormRepository) GetSummary(ctx context.Context, userID string, includeCompleted bool) (Summary, error) {
	now := time.Now().UTC()
	out := Summary{
		Workspaces:          []WorkspaceSummary{},
		MyTasks:             []HomeTask{},
		UpcomingSchedules:   []HomeSchedule{},
		ActiveVoiceSessions: []HomeVoiceSession{},
		NeedsAttention:      []AttentionItem{},
	}

	workspaces, wsNames, err := r.loadWorkspaces(ctx, userID)
	if err != nil {
		return Summary{}, err
	}
	out.Workspaces = workspaces
	out.Onboarding.HasWorkspace = len(workspaces) > 0

	if err := r.enrichOnboarding(ctx, userID, &out); err != nil {
		return Summary{}, err
	}

	if len(workspaces) > 0 {
		wsIDs := make([]string, 0, len(workspaces))
		for _, ws := range workspaces {
			wsIDs = append(wsIDs, ws.ID)
		}
		if err := r.loadMyTasks(ctx, userID, wsIDs, wsNames, includeCompleted, now, &out); err != nil {
			return Summary{}, err
		}
		if err := r.loadUpcomingSchedules(ctx, wsIDs, wsNames, now, &out); err != nil {
			return Summary{}, err
		}
		if err := r.loadActiveVoice(ctx, wsIDs, wsNames, &out); err != nil {
			return Summary{}, err
		}
		if err := r.loadOpenBlockers(ctx, wsIDs, wsNames, &out); err != nil {
			return Summary{}, err
		}
		r.appendOverdueAttention(&out)
	}

	var unread int64
	if err := r.db.WithContext(ctx).
		Table("notifications").
		Where("user_id = ? AND is_read = FALSE", userID).
		Count(&unread).Error; err != nil {
		return Summary{}, err
	}
	out.UnreadNotifications = int(unread)
	return out, nil
}

func (r *GormRepository) loadWorkspaces(ctx context.Context, userID string) ([]WorkspaceSummary, map[string]string, error) {
	var rows []WorkspaceSummary
	err := r.db.WithContext(ctx).Raw(`
		WITH my_spaces AS (
			SELECT w.id, w.name, w.description, wm.role AS my_role, w.created_at
			FROM workspaces w
			JOIN workspace_members wm ON wm.workspace_id = w.id
			WHERE wm.user_id = ?
		),
		member_counts AS (
			SELECT m.workspace_id, COUNT(*) AS member_count
			FROM workspace_members m
			JOIN my_spaces ms ON ms.id = m.workspace_id
			GROUP BY m.workspace_id
		),
		task_counts AS (
			SELECT t.workspace_id,
				COUNT(*) AS total_tasks,
				COUNT(*) FILTER (WHERE t.status = 'not_started') AS not_started_tasks,
				COUNT(*) FILTER (WHERE t.status = 'in_progress') AS in_progress_tasks,
				COUNT(*) FILTER (WHERE t.status = 'completed') AS completed_tasks
			FROM tasks t
			JOIN my_spaces ms ON ms.id = t.workspace_id
			GROUP BY t.workspace_id
		),
		blocker_counts AS (
			SELECT tc.workspace_id, COUNT(*) AS open_blockers
			FROM task_checkins tc
			JOIN my_spaces ms ON ms.id = tc.workspace_id
			WHERE (tc.has_blocker = TRUE OR tc.needs_help = TRUE)
			  AND tc.blocker_status IN ('open', 'acknowledged')
			GROUP BY tc.workspace_id
		),
		voice_counts AS (
			SELECT vp.workspace_id, COUNT(*) AS active_voice_count
			FROM voice_participants vp
			JOIN my_spaces ms ON ms.id = vp.workspace_id
			GROUP BY vp.workspace_id
		)
		SELECT
			ms.id,
			ms.name,
			ms.description,
			ms.my_role,
			ms.created_at,
			COALESCE(mc.member_count, 0) AS member_count,
			COALESCE(tc.total_tasks, 0) AS total_tasks,
			COALESCE(tc.not_started_tasks, 0) AS not_started_tasks,
			COALESCE(tc.in_progress_tasks, 0) AS in_progress_tasks,
			COALESCE(tc.completed_tasks, 0) AS completed_tasks,
			COALESCE(bc.open_blockers, 0) AS open_blockers,
			COALESCE(vc.active_voice_count, 0) AS active_voice_count
		FROM my_spaces ms
		LEFT JOIN member_counts mc ON mc.workspace_id = ms.id
		LEFT JOIN task_counts tc ON tc.workspace_id = ms.id
		LEFT JOIN blocker_counts bc ON bc.workspace_id = ms.id
		LEFT JOIN voice_counts vc ON vc.workspace_id = ms.id
		ORDER BY ms.created_at DESC
	`, userID).Scan(&rows).Error
	if err != nil {
		return nil, nil, err
	}

	wsNames := make(map[string]string, len(rows))
	for i := range rows {
		wsNames[rows[i].ID] = rows[i].Name
		if rows[i].TotalTasks > 0 {
			rows[i].ProgressPercent = (rows[i].CompletedTasks * 100) / rows[i].TotalTasks
		}
	}
	if rows == nil {
		rows = []WorkspaceSummary{}
	}
	return rows, wsNames, nil
}

func (r *GormRepository) enrichOnboarding(ctx context.Context, userID string, out *Summary) error {
	var oauthCount int64
	if err := r.db.WithContext(ctx).Table("oauth_connections").Where("user_id = ?", userID).Count(&oauthCount).Error; err != nil {
		return err
	}
	out.Onboarding.GoogleConnected = oauthCount > 0

	for _, ws := range out.Workspaces {
		if ws.MemberCount > 1 {
			out.Onboarding.HasInvitedMember = true
		}
		if ws.TotalTasks > 0 {
			out.Onboarding.HasTask = true
		}
	}
	if !out.Onboarding.HasInvitedMember && len(out.Workspaces) > 0 {
		var invCount int64
		if err := r.db.WithContext(ctx).Table("invitations").Where("created_by = ? AND revoked_at IS NULL", userID).Count(&invCount).Error; err != nil {
			return err
		}
		out.Onboarding.HasInvitedMember = invCount > 0
	}
	return nil
}

func (r *GormRepository) loadMyTasks(ctx context.Context, userID string, wsIDs []string, wsNames map[string]string, includeCompleted bool, now time.Time, out *Summary) error {
	type row struct {
		ID          string     `gorm:"column:id"`
		WorkspaceID string     `gorm:"column:workspace_id"`
		Title       string     `gorm:"column:title"`
		Status      string     `gorm:"column:status"`
		Priority    string     `gorm:"column:priority"`
		DueAt       *time.Time `gorm:"column:due_at"`
		Version     int        `gorm:"column:version"`
	}
	q := r.db.WithContext(ctx).
		Table("tasks").
		Select("id, workspace_id, title, status, priority, due_at, version").
		Where("workspace_id IN ? AND assignee_id = ?", wsIDs, userID)
	if !includeCompleted {
		q = q.Where("status <> 'completed'")
	}
	var rows []row
	if err := q.Order("due_at ASC NULLS LAST, created_at ASC").Limit(100).Find(&rows).Error; err != nil {
		return err
	}
	for _, item := range rows {
		out.MyTasks = append(out.MyTasks, HomeTask{
			ID:            item.ID,
			WorkspaceID:   item.WorkspaceID,
			WorkspaceName: wsNames[item.WorkspaceID],
			Title:         item.Title,
			Status:        item.Status,
			Priority:      item.Priority,
			DueAt:         item.DueAt,
			Urgency:       ClassifyUrgency(item.Status, item.DueAt, now),
			Version:       item.Version,
		})
	}
	SortHomeTasks(out.MyTasks)
	return nil
}

func (r *GormRepository) loadUpcomingSchedules(ctx context.Context, wsIDs []string, wsNames map[string]string, now time.Time, out *Summary) error {
	var rows []HomeSchedule
	err := r.db.WithContext(ctx).
		Table("schedules").
		Select("id, workspace_id, title, starts_at, ends_at, location_or_link").
		Where("workspace_id IN ? AND ends_at >= ?", wsIDs, now).
		Order("starts_at ASC").
		Limit(20).
		Scan(&rows).Error
	if err != nil {
		return err
	}
	for i := range rows {
		rows[i].WorkspaceName = wsNames[rows[i].WorkspaceID]
	}
	if rows != nil {
		out.UpcomingSchedules = rows
	}
	return nil
}

func (r *GormRepository) loadActiveVoice(ctx context.Context, wsIDs []string, wsNames map[string]string, out *Summary) error {
	type row struct {
		WorkspaceID      string `gorm:"column:workspace_id"`
		ParticipantCount int    `gorm:"column:participant_count"`
	}
	var rows []row
	err := r.db.WithContext(ctx).
		Table("voice_participants").
		Select("workspace_id, COUNT(*) AS participant_count").
		Where("workspace_id IN ?", wsIDs).
		Group("workspace_id").
		Scan(&rows).Error
	if err != nil {
		return err
	}
	for _, item := range rows {
		if item.ParticipantCount <= 0 {
			continue
		}
		out.ActiveVoiceSessions = append(out.ActiveVoiceSessions, HomeVoiceSession{
			WorkspaceID:      item.WorkspaceID,
			WorkspaceName:    wsNames[item.WorkspaceID],
			RoomName:         "coora-ws-" + item.WorkspaceID,
			ParticipantCount: item.ParticipantCount,
		})
	}
	return nil
}

func (r *GormRepository) loadOpenBlockers(ctx context.Context, wsIDs []string, wsNames map[string]string, out *Summary) error {
	type row struct {
		CheckinID   string    `gorm:"column:checkin_id"`
		WorkspaceID string    `gorm:"column:workspace_id"`
		TaskID      string    `gorm:"column:task_id"`
		TaskTitle   string    `gorm:"column:task_title"`
		BlockerText string    `gorm:"column:blocker_text"`
		Note        string    `gorm:"column:note"`
		CreatedAt   time.Time `gorm:"column:created_at"`
	}
	var rows []row
	err := r.db.WithContext(ctx).Raw(`
		SELECT
			tc.id AS checkin_id,
			tc.workspace_id,
			tc.task_id,
			t.title AS task_title,
			tc.blocker_text,
			tc.note,
			tc.created_at
		FROM task_checkins tc
		JOIN tasks t ON t.id = tc.task_id
		WHERE tc.workspace_id IN ?
		  AND (tc.has_blocker = TRUE OR tc.needs_help = TRUE)
		  AND tc.blocker_status IN ('open', 'acknowledged')
		ORDER BY tc.created_at DESC
		LIMIT 20
	`, wsIDs).Scan(&rows).Error
	if err != nil {
		return err
	}
	for _, b := range rows {
		detail := b.BlockerText
		if detail == "" {
			detail = b.Note
		}
		out.NeedsAttention = append(out.NeedsAttention, AttentionItem{
			Kind:          "blocker",
			WorkspaceID:   b.WorkspaceID,
			WorkspaceName: wsNames[b.WorkspaceID],
			TaskID:        b.TaskID,
			TaskTitle:     b.TaskTitle,
			CheckinID:     b.CheckinID,
			Detail:        detail,
			CreatedAt:     b.CreatedAt,
		})
	}
	return nil
}

func (r *GormRepository) appendOverdueAttention(out *Summary) {
	for _, t := range out.MyTasks {
		if t.Urgency != "overdue" {
			continue
		}
		out.NeedsAttention = append(out.NeedsAttention, AttentionItem{
			Kind:          "overdue_task",
			WorkspaceID:   t.WorkspaceID,
			WorkspaceName: t.WorkspaceName,
			TaskID:        t.ID,
			TaskTitle:     t.Title,
			Detail:        "Deadline terlewat",
			DueAt:         t.DueAt,
		})
	}
}
