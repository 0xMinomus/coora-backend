-- Notifications Center & Task Progress Check-ins / Blocker Tracking (Semifinal Scope PR #11)

CREATE TABLE IF NOT EXISTS notifications (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id      UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    task_id      UUID NULL REFERENCES tasks(id) ON DELETE CASCADE,
    schedule_id  UUID NULL REFERENCES schedules(id) ON DELETE CASCADE,
    kind         TEXT NOT NULL CHECK (kind IN ('deadline_upcoming', 'deadline_overdue', 'task_assigned', 'blocker_reported', 'blocker_resolved', 'reminder')),
    title        TEXT NOT NULL,
    body         TEXT NOT NULL DEFAULT '',
    dedup_key    TEXT NOT NULL,
    is_read      BOOLEAN NOT NULL DEFAULT FALSE,
    read_at      TIMESTAMPTZ NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (user_id, dedup_key)
);
CREATE INDEX IF NOT EXISTS idx_notifications_user_read ON notifications(user_id, is_read, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_notifications_workspace ON notifications(workspace_id, created_at DESC);

CREATE TABLE IF NOT EXISTS task_checkins (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id     UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    task_id          UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    author_id        UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    progress_percent INTEGER NOT NULL CHECK (progress_percent >= 0 AND progress_percent <= 100) DEFAULT 0,
    note             TEXT NOT NULL DEFAULT '',
    has_blocker      BOOLEAN NOT NULL DEFAULT FALSE,
    blocker_text     TEXT NOT NULL DEFAULT '',
    needs_help       BOOLEAN NOT NULL DEFAULT FALSE,
    blocker_status   TEXT NOT NULL CHECK (blocker_status IN ('none', 'open', 'acknowledged', 'resolved')) DEFAULT 'none',
    coordinator_note TEXT NOT NULL DEFAULT '',
    resolved_by      UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    resolved_at      TIMESTAMPTZ NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_task_checkins_workspace_task ON task_checkins(workspace_id, task_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_task_checkins_blockers ON task_checkins(workspace_id, blocker_status, created_at DESC);
