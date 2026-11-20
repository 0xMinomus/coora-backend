-- Coora Backend Initial Schema for Supabase PostgreSQL (Direct PostgreSQL / Non Data API)
-- Custom Go Auth (non Supabase Auth) + Server-Side Workspace Isolation

CREATE TABLE IF NOT EXISTS users (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    email         TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    display_name  TEXT NOT NULL,
    avatar_url    TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS refresh_tokens (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_refresh_tokens_user_id ON refresh_tokens(user_id);

CREATE TABLE IF NOT EXISTS workspaces (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    created_by  UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS workspace_members (
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id      UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role         TEXT NOT NULL CHECK (role IN ('owner', 'member')) DEFAULT 'member',
    joined_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (workspace_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_workspace_members_user_id ON workspace_members(user_id);

CREATE TABLE IF NOT EXISTS invitations (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    created_by   UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    email        TEXT NOT NULL DEFAULT '',
    token_hash   TEXT NOT NULL UNIQUE,
    role         TEXT NOT NULL CHECK (role IN ('owner', 'member')) DEFAULT 'member',
    expires_at   TIMESTAMPTZ NOT NULL,
    accepted_at  TIMESTAMPTZ NULL,
    accepted_by  UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    revoked_at   TIMESTAMPTZ NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_invitations_workspace_id ON invitations(workspace_id);

CREATE TABLE IF NOT EXISTS tasks (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    title        TEXT NOT NULL,
    description  TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL CHECK (status IN ('not_started', 'in_progress', 'completed')) DEFAULT 'not_started',
    priority     TEXT NOT NULL CHECK (priority IN ('low', 'medium', 'high')) DEFAULT 'medium',
    position     INTEGER NOT NULL DEFAULT 0,
    labels       TEXT[] NOT NULL DEFAULT '{}',
    assignee_id  UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    due_at       TIMESTAMPTZ NULL,
    version      INTEGER NOT NULL DEFAULT 1,
    created_by   UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_tasks_workspace_status_pos ON tasks(workspace_id, status, position);
CREATE INDEX IF NOT EXISTS idx_tasks_assignee_id ON tasks(assignee_id);

CREATE TABLE IF NOT EXISTS messages (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    channel      TEXT NOT NULL DEFAULT 'general',
    sender_id    UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    content      TEXT NOT NULL,
    reply_to_id  UUID NULL REFERENCES messages(id) ON DELETE SET NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    edited_at    TIMESTAMPTZ NULL
);
CREATE INDEX IF NOT EXISTS idx_messages_workspace_channel_created ON messages(workspace_id, channel, created_at DESC);

CREATE TABLE IF NOT EXISTS schedules (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id     UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    title            TEXT NOT NULL,
    description      TEXT NOT NULL DEFAULT '',
    starts_at        TIMESTAMPTZ NOT NULL,
    ends_at          TIMESTAMPTZ NOT NULL,
    location_or_link TEXT NOT NULL DEFAULT '',
    created_by       UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (ends_at > starts_at)
);
CREATE INDEX IF NOT EXISTS idx_schedules_workspace_starts ON schedules(workspace_id, starts_at);

CREATE TABLE IF NOT EXISTS schedule_availabilities (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id      UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    slot_start   TIMESTAMPTZ NOT NULL,
    slot_end     TIMESTAMPTZ NOT NULL,
    status       TEXT NOT NULL CHECK (status IN ('available', 'maybe', 'unavailable')) DEFAULT 'available',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (slot_end > slot_start)
);
CREATE INDEX IF NOT EXISTS idx_schedule_avail_workspace ON schedule_availabilities(workspace_id, slot_start);

CREATE TABLE IF NOT EXISTS reminders (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id    UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    target_type     TEXT NOT NULL CHECK (target_type IN ('task', 'schedule')),
    target_id       UUID NOT NULL,
    remind_at       TIMESTAMPTZ NOT NULL,
    delivery_status TEXT NOT NULL CHECK (delivery_status IN ('pending', 'sent', 'cancelled')) DEFAULT 'pending',
    sent_at         TIMESTAMPTZ NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_reminders_due ON reminders(delivery_status, remind_at);

CREATE TABLE IF NOT EXISTS oauth_connections (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id           UUID NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
    provider          TEXT NOT NULL DEFAULT 'google',
    google_email      TEXT NOT NULL DEFAULT '',
    granted_scope     TEXT NOT NULL DEFAULT '',
    refresh_token_enc TEXT NOT NULL,
    access_token_enc  TEXT NOT NULL DEFAULT '',
    token_expiry      TIMESTAMPTZ NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS google_file_links (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id   UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    owner_user_id  UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    google_file_id TEXT NOT NULL,
    file_type      TEXT NOT NULL CHECK (file_type IN ('doc', 'sheet', 'slide')),
    title          TEXT NOT NULL,
    mime_type      TEXT NOT NULL,
    web_view_url   TEXT NOT NULL,
    embed_url      TEXT NOT NULL,
    shared_anyone  BOOLEAN NOT NULL DEFAULT FALSE,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (workspace_id, google_file_id)
);
CREATE INDEX IF NOT EXISTS idx_google_file_links_workspace ON google_file_links(workspace_id, created_at DESC);

CREATE TABLE IF NOT EXISTS voice_sessions (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    room_name    TEXT NOT NULL,
    status       TEXT NOT NULL CHECK (status IN ('active', 'ended')) DEFAULT 'active',
    started_by   UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    started_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ended_at     TIMESTAMPTZ NULL
);
CREATE INDEX IF NOT EXISTS idx_voice_sessions_workspace_status ON voice_sessions(workspace_id, status);
