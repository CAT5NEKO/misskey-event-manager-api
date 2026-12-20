DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM data_migration_markers
        WHERE name = '018_backfill_event_notification_deliveries'
    ) THEN
        INSERT INTO event_notification_deliveries (event_id, user_id, notification_type, timing_minutes)
        SELECT DISTINCT e.id, u.id, 'reminder', arr.timing
        FROM events e
        CROSS JOIN LATERAL unnest(e.notification_timing) WITH ORDINALITY AS arr(timing, idx)
        JOIN users u ON (
            u.id = e.creator_id
            OR EXISTS (
                SELECT 1 FROM event_participants ep
                WHERE ep.event_id = e.id
                  AND ep.user_id = u.id
                  AND ep.status <> 'declined'
            )
        )
        WHERE e.notified_at[arr.idx::int] IS NOT NULL
        ON CONFLICT DO NOTHING;

        INSERT INTO event_notification_deliveries (event_id, user_id, notification_type, timing_minutes)
        SELECT e.id, e.creator_id, 'decision', 0
        FROM events e
        WHERE e.decision_notified_at IS NOT NULL
        ON CONFLICT DO NOTHING;

        INSERT INTO event_notification_deliveries (event_id, user_id, notification_type, timing_minutes)
        SELECT DISTINCT e.id, av.user_id, 'finalize', 0
        FROM events e
        JOIN event_availability av ON av.event_id = e.id
        WHERE e.finalize_notified_at IS NOT NULL
        ON CONFLICT DO NOTHING;

        INSERT INTO data_migration_markers (name)
        VALUES ('018_backfill_event_notification_deliveries');
    END IF;
END
$$;
