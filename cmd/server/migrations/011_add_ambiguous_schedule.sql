ALTER TABLE events ADD COLUMN IF NOT EXISTS schedule_mode VARCHAR(20) NOT NULL DEFAULT 'normal';
ALTER TABLE events ADD COLUMN IF NOT EXISTS candidate_dates DATE[] NOT NULL DEFAULT '{}';
ALTER TABLE events ADD COLUMN IF NOT EXISTS finalized_at TIMESTAMPTZ;
ALTER TABLE events ADD COLUMN IF NOT EXISTS decision_notified_at TIMESTAMPTZ;
ALTER TABLE events ADD COLUMN IF NOT EXISTS finalize_notified_at TIMESTAMPTZ;

CREATE TABLE IF NOT EXISTS event_availability (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    event_id UUID NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    marks TEXT[] NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ DEFAULT NOW(),
    updated_at TIMESTAMPTZ DEFAULT NOW(),
    UNIQUE(event_id, user_id)
);

CREATE INDEX IF NOT EXISTS idx_event_availability_event ON event_availability(event_id);
