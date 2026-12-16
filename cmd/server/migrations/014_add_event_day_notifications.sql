ALTER TABLE users ADD COLUMN IF NOT EXISTS notify_on_event_day BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE IF NOT EXISTS event_day_notification_deliveries (
    event_id UUID NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    event_date DATE NOT NULL,
    claimed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (event_id, user_id, event_date)
);

CREATE INDEX IF NOT EXISTS idx_events_event_date ON events(event_date);
