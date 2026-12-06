ALTER TABLE recording_events
    DROP CONSTRAINT recording_events_event_type_check;

ALTER TABLE recording_events
    ADD CONSTRAINT recording_events_event_type_check
    CHECK (event_type IN ('created','upload_started','finalizing','uploaded','failed','cancelled','expired','deletion_requested','deleted'));
