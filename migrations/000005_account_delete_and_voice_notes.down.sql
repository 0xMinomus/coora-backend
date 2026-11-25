ALTER TABLE messages
    DROP COLUMN IF EXISTS audio_duration_ms,
    DROP COLUMN IF EXISTS audio_mime_type,
    DROP COLUMN IF EXISTS voice_note_id,
    DROP COLUMN IF EXISTS message_type;

DROP TABLE IF EXISTS chat_voice_notes;
DROP INDEX IF EXISTS idx_users_active_email;
ALTER TABLE users DROP COLUMN IF EXISTS deleted_at;
