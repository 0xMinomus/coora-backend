-- Soft-delete + PII anonymization support for user accounts, and chat voice note storage/metadata.

ALTER TABLE users ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ NULL;
CREATE INDEX IF NOT EXISTS idx_users_active_email ON users(email) WHERE deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS chat_voice_notes (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id UUID NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    uploader_id  UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    mime_type    TEXT NOT NULL,
    duration_ms  INTEGER NOT NULL DEFAULT 0 CHECK (duration_ms >= 0 AND duration_ms <= 600000),
    size_bytes   INTEGER NOT NULL CHECK (size_bytes > 0 AND size_bytes <= 5242880),
    audio_data   BYTEA NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_chat_voice_notes_workspace ON chat_voice_notes(workspace_id, created_at DESC);

ALTER TABLE messages
    ADD COLUMN IF NOT EXISTS message_type TEXT NOT NULL DEFAULT 'text' CHECK (message_type IN ('text', 'voice_note')),
    ADD COLUMN IF NOT EXISTS voice_note_id UUID NULL REFERENCES chat_voice_notes(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS audio_mime_type TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS audio_duration_ms INTEGER NOT NULL DEFAULT 0;
