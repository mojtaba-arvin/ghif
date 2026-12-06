DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM recording_events WHERE event_type='upload_started') THEN
        RAISE EXCEPTION 'cannot roll back upload_started events without losing lifecycle audit history';
    END IF;
END $$;

ALTER TABLE recording_events
    DROP CONSTRAINT recording_events_event_type_check;

ALTER TABLE recording_events
    ADD CONSTRAINT recording_events_event_type_check
    CHECK (event_type IN ('created','finalizing','uploaded','failed','cancelled','expired','deletion_requested','deleted'));
