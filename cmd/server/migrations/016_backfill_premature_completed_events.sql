CREATE TABLE IF NOT EXISTS data_migration_markers (
    name VARCHAR(255) PRIMARY KEY,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM data_migration_markers
        WHERE name = '016_backfill_premature_completed_events'
    ) THEN
        UPDATE events
        SET status = 'active', updated_at = NOW()
        WHERE status = 'completed'
          AND schedule_mode = 'normal'
          AND event_date IS NOT NULL
          AND event_date > NOW()
          AND deadline IS NOT NULL
          AND deadline <= NOW();

        INSERT INTO data_migration_markers (name)
        VALUES ('016_backfill_premature_completed_events');
    END IF;
END
$$;
