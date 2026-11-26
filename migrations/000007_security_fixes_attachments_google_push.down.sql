DROP TABLE IF EXISTS app_settings;
DROP TABLE IF EXISTS push_subscriptions;

ALTER TABLE messages DROP CONSTRAINT IF EXISTS messages_message_type_check;
ALTER TABLE messages
    DROP COLUMN IF EXISTS attachment_id,
    DROP COLUMN IF EXISTS attachment_name,
    DROP COLUMN IF EXISTS attachment_mime_type,
    DROP COLUMN IF EXISTS attachment_size_bytes;
ALTER TABLE messages
    ADD CONSTRAINT messages_message_type_check
    CHECK (message_type IN ('text', 'voice_note'));

DROP TABLE IF EXISTS chat_attachments;

ALTER TABLE google_file_links DROP CONSTRAINT IF EXISTS google_file_links_file_type_check;
ALTER TABLE google_file_links
    ADD CONSTRAINT google_file_links_file_type_check
    CHECK (file_type IN ('doc', 'sheet', 'slide'));

DROP INDEX IF EXISTS idx_voice_sessions_active_ws;
ALTER TABLE schedules DROP COLUMN IF EXISTS color;
DROP TABLE IF EXISTS auth_ephemeral_tickets;
ALTER TABLE google_login_codes DROP COLUMN IF EXISTS code_challenge;
DROP INDEX IF EXISTS idx_refresh_tokens_family;
ALTER TABLE refresh_tokens
    DROP COLUMN IF EXISTS family_id,
    DROP COLUMN IF EXISTS family_expires_at;
