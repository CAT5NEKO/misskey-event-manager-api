ALTER TABLE users ADD COLUMN IF NOT EXISTS bio TEXT NOT NULL DEFAULT '' CHECK (char_length(bio) <= 200);
ALTER TABLE users ADD COLUMN IF NOT EXISTS hide_past_events BOOLEAN NOT NULL DEFAULT FALSE;
CREATE INDEX IF NOT EXISTS idx_event_participants_user_status ON event_participants(user_id, status, event_id);
