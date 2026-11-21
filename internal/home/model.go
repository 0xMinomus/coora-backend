package home

import (
	"sort"
	"time"
)

// Summary aggregates cross-workspace onboarding, workspaces, tasks, schedules, voice, and blockers for F-02/F-03 Beranda.
type Summary struct {
	Onboarding          OnboardingStatus   `json:"onboarding"`
	Workspaces          []WorkspaceSummary `json:"workspaces"`
	MyTasks             []HomeTask         `json:"my_tasks"`
	UpcomingSchedules   []HomeSchedule     `json:"upcoming_schedules"`
	ActiveVoiceSessions []HomeVoiceSession `json:"active_voice_sessions"`
	NeedsAttention      []AttentionItem    `json:"needs_attention"`
	UnreadNotifications int                `json:"unread_notifications"`
}

// OnboardingStatus tracks the 4-step F-02 onboarding checklist.
type OnboardingStatus struct {
	HasWorkspace     bool `json:"has_workspace"`
	HasInvitedMember bool `json:"has_invited_member"`
	GoogleConnected  bool `json:"google_connected"`
	HasTask          bool `json:"has_task"`
}

// WorkspaceSummary holds workspace card details plus task completion percentage and active voice count.
type WorkspaceSummary struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Description      string    `json:"description"`
	MyRole           string    `json:"my_role"`
	MemberCount      int       `json:"member_count"`
	TotalTasks       int       `json:"total_tasks"`
	NotStartedTasks  int       `json:"not_started_tasks"`
	InProgressTasks  int       `json:"in_progress_tasks"`
	CompletedTasks   int       `json:"completed_tasks"`
	ProgressPercent  int       `json:"progress_percent"`
	OpenBlockers     int       `json:"open_blockers"`
	ActiveVoiceCount int       `json:"active_voice_count"`
	CreatedAt        time.Time `json:"created_at"`
}

// HomeTask represents a task assigned to the current user across any workspace.
type HomeTask struct {
	ID            string     `json:"id"`
	WorkspaceID   string     `json:"workspace_id"`
	WorkspaceName string     `json:"workspace_name"`
	Title         string     `json:"title"`
	Status        string     `json:"status"`
	Priority      string     `json:"priority"`
	DueAt         *time.Time `json:"due_at,omitempty"`
	Urgency       string     `json:"urgency"`
	Version       int        `json:"version"`
}

// HomeSchedule represents an upcoming schedule item across any workspace.
type HomeSchedule struct {
	ID             string    `json:"id"`
	WorkspaceID    string    `json:"workspace_id"`
	WorkspaceName  string    `json:"workspace_name"`
	Title          string    `json:"title"`
	StartsAt       time.Time `json:"starts_at"`
	EndsAt         time.Time `json:"ends_at"`
	LocationOrLink string    `json:"location_or_link"`
}

// HomeVoiceSession represents an active voice room in one of the user's workspaces.
type HomeVoiceSession struct {
	WorkspaceID      string `json:"workspace_id"`
	WorkspaceName    string `json:"workspace_name"`
	RoomName         string `json:"room_name"`
	ParticipantCount int    `json:"participant_count"`
}

// AttentionItem surfaces open blockers and overdue tasks requiring follow-up across workspaces.
type AttentionItem struct {
	Kind          string     `json:"kind"`
	WorkspaceID   string     `json:"workspace_id"`
	WorkspaceName string     `json:"workspace_name"`
	TaskID        string     `json:"task_id"`
	TaskTitle     string     `json:"task_title"`
	CheckinID     string     `json:"checkin_id,omitempty"`
	Detail        string     `json:"detail"`
	DueAt         *time.Time `json:"due_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

// ClassifyUrgency buckets a task deadline relative to now for F-03 display ("overdue", "due_soon", "upcoming", "none").
func ClassifyUrgency(status string, dueAt *time.Time, now time.Time) string {
	if dueAt == nil || status == "completed" {
		return "none"
	}
	if dueAt.Before(now) {
		return "overdue"
	}
	if dueAt.Sub(now) <= 24*time.Hour {
		return "due_soon"
	}
	return "upcoming"
}

func urgencyRank(urgency string) int {
	switch urgency {
	case "overdue":
		return 0
	case "due_soon":
		return 1
	case "upcoming":
		return 2
	default:
		return 3
	}
}

// SortHomeTasks orders tasks by urgency rank first, then earliest due_at, then title.
func SortHomeTasks(tasks []HomeTask) {
	sort.SliceStable(tasks, func(i, j int) bool {
		ri, rj := urgencyRank(tasks[i].Urgency), urgencyRank(tasks[j].Urgency)
		if ri != rj {
			return ri < rj
		}
		di, dj := tasks[i].DueAt, tasks[j].DueAt
		if di != nil && dj != nil && !di.Equal(*dj) {
			return di.Before(*dj)
		}
		if (di != nil) != (dj != nil) {
			return di != nil
		}
		return tasks[i].Title < tasks[j].Title
	})
}
