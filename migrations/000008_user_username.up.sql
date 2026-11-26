ALTER TABLE users ADD COLUMN IF NOT EXISTS username TEXT;
ALTER TABLE users ADD COLUMN IF NOT EXISTS username_changed_at TIMESTAMPTZ;

DO $$
DECLARE
	rec RECORD;
	raw_base TEXT;
	candidate TEXT;
	suffix INT;
BEGIN
	FOR rec IN
		SELECT id, email
		FROM users
		WHERE deleted_at IS NULL AND (username IS NULL OR btrim(username) = '')
		ORDER BY created_at ASC, id ASC
	LOOP
		raw_base := regexp_replace(lower(split_part(rec.email, '@', 1)), '[^a-z0-9._]', '', 'g');
		IF char_length(raw_base) = 0 THEN
			raw_base := 'user';
		END IF;
		IF char_length(raw_base) < 3 THEN
			raw_base := rpad(raw_base, 3, '0');
		END IF;
		raw_base := left(raw_base, 20);

		candidate := raw_base;
		suffix := 1;
		WHILE EXISTS (
			SELECT 1
			FROM users u
			WHERE u.deleted_at IS NULL
			  AND u.id <> rec.id
			  AND u.username IS NOT NULL
			  AND lower(u.username) = lower(candidate)
		) LOOP
			suffix := suffix + 1;
			candidate := left(raw_base, 20 - char_length('_' || suffix::text)) || '_' || suffix::text;
		END LOOP;

		UPDATE users SET username = candidate WHERE id = rec.id;
	END LOOP;
END $$;

CREATE UNIQUE INDEX IF NOT EXISTS idx_users_username_lower
	ON users (LOWER(username))
	WHERE deleted_at IS NULL AND username IS NOT NULL AND username <> '';
