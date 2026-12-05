DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM recording_metadata_idempotency) THEN
        RAISE EXCEPTION 'cannot roll back metadata idempotency outcomes after they have been written';
    END IF;
    IF EXISTS (
        SELECT 1
        FROM recordings
        WHERE status = 'created'
           OR expected_size IS NULL
           OR expected_sha256 IS NULL
           OR content_type IS NULL
           OR recorded_at IS NOT NULL
           OR content_type_hint IS NOT NULL
           OR client_reference IS NOT NULL
    ) THEN
        RAISE EXCEPTION 'cannot roll back while standalone recording metadata exists';
    END IF;
END $$;

DROP TABLE recording_metadata_idempotency;

ALTER TABLE recordings
    DROP COLUMN recorded_at,
    DROP COLUMN content_type_hint,
    DROP COLUMN client_reference;

ALTER TABLE recordings
    ALTER COLUMN content_type SET NOT NULL,
    ALTER COLUMN expected_size SET NOT NULL,
    ALTER COLUMN expected_sha256 SET NOT NULL;

ALTER TABLE recordings
    DROP CONSTRAINT recordings_status_check;

ALTER TABLE recordings
    ADD CONSTRAINT recordings_status_check
    CHECK (status IN ('uploading', 'finalizing', 'uploaded', 'deletion_pending', 'deleted', 'failed', 'expired', 'cancelled'));
