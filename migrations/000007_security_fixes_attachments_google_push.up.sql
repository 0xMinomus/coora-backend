-- Migration 000007:
-- 1. Refresh token family replay detection & PKCE login code challenge
-- 2. Ephemeral single-use tickets (Drive OAuth start & WebSocket/audio ticket)
-- 3. Schedule color, active voice session uniqueness
-- 4. Google Forms & Google Notes link support
-- 5. Chat attachments (image, document, audio)
-- 6. Web Push subscriptions & app settings (auto VAPID keys)

ALTER TABLE refresh_tokens
    ADD COLUMN IF NOT EXISTS family_id UUID NULL,
    ADD COLUMN IF NOT EXISTS family_expires_at TIMESTAMPTZ NULL;
CREATE INDEX IF NOT EXISTS idx_refresh_tokens_family ON refresh_tokens(family_id) WHERE revoked_at IS NULL;

ALTER TABLE google_login_codes
    ADD COLUMN IF NOT EXISTS code_challenge TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS auth_ephemeral_tickets (
    ticket_hash TEXT PRIMARY KEY,
    purpose     TEXT NOT NULL CHECK (purpose IN ('drive_oauth', 'ws')),
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at  TIMESTAMPTZ NOT NULL,
    used_at     TIMESTAMPTZ NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_auth_ephemeral_tickets_expires ON auth_ephemeral_tickets(expires_at);
ALTER TABLE auth_ephemeral_tickets ENABLE ROW LEVEL SECURITY;

ALTER TABLE schedules
    ADD COLUMN IF NOT EXISTS color TEXT NOT NULL DEFAULT '';

-- Clean up any legacy duplicate active voice sessions before enforcing unique active session per workspace.
UPDATE voice_sessions
SET status = 'ended', ended_at = COALESCE(ended_at, NOW())
WHERE status = 'active'
  AND id NOT IN (
      SELECT DISTINCT ON (workspace_id) id
      FROM voice_sessions
      WHERE status = 'active'
      ORDER BY workspace_id, started_at DESC
  );
CREATE UNIQUE INDEX IF NOT EXISTS idx_voice_sessions_active_ws
    ON voice_sessions(workspace_id) WHERE status = 'active';

-- Expand google_file_links.file_type to allow Google Forms ('form') and Google Notes ('note').
DO $$
DECLARE r RECORD;
BEGIN
    FOR r IN
        SELECT conname
        FROM pg_constraint
        WHERE conrelid = 'public.google_file_links'::regclass
          AND contype = 'c'
          AND pg_get_constraintdef(oid) ILIKE '%file_type%'
    LOOP
        EXECUTE format('ALTER TABLE public.google_file_links DROP CONSTRAINT IF EXISTS %I', r.conname);
    END LOOP;
END $$;
ALTER TABLE google_file_links
    ADD CONSTRAINT google_file_links_file_type_check
    CHECK (file_type IN ('doc', 'sheet', 'slide', 'form', 'note'));

-- General chat attachments (photo, document, audio).
CREATE TABLE IF NOT EXISTS chat_attachments (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    uploader_id  UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    kind         TEXT NOT NULL CHECK (kind IN ('image', 'document', 'audio')),
    file_name    TEXT NOT NULL DEFAULT '',
    mime_type    TEXT NOT NULL,
    size_bytes   INTEGER NOT NULL CHECK (size_bytes > 0 AND size_bytes <= 10485760),
    data         BYTEA NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_chat_attachments_workspace ON chat_attachments(workspace_id, created_at DESC);
ALTER TABLE chat_attachments ENABLE ROW LEVEL SECURITY;

DO $$
DECLARE r RECORD;
BEGIN
    FOR r IN
        SELECT conname
        FROM pg_constraint
        WHERE conrelid = 'public.messages'::regclass
          AND contype = 'c'
          AND pg_get_constraintdef(oid) ILIKE '%message_type%'
    LOOP
        EXECUTE format('ALTER TABLE public.messages DROP CONSTRAINT IF EXISTS %I', r.conname);
    END LOOP;
END $$;
ALTER TABLE messages
    ADD COLUMN IF NOT EXISTS attachment_id UUID NULL REFERENCES chat_attachments(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS attachment_name TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS attachment_mime_type TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS attachment_size_bytes INTEGER NOT NULL DEFAULT 0;
ALTER TABLE messages
    ADD CONSTRAINT messages_message_type_check
    CHECK (message_type IN ('text', 'voice_note', 'image', 'document', 'audio'));

-- Web Push subscriptions & persistent VAPID key storage.
CREATE TABLE IF NOT EXISTS push_subscriptions (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    endpoint    TEXT NOT NULL UNIQUE,
    p256dh      TEXT NOT NULL,
    auth_secret TEXT NOT NULL,
    user_agent  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_push_subscriptions_user ON push_subscriptions(user_id);
ALTER TABLE push_subscriptions ENABLE ROW LEVEL SECURITY;

CREATE TABLE IF NOT EXISTS app_settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
ALTER TABLE app_settings ENABLE ROW LEVEL SECURITY;
