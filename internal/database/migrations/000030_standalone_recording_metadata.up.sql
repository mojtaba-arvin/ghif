ALTER TABLE recordings
    DROP CONSTRAINT recordings_status_check;

ALTER TABLE recordings
    ADD CONSTRAINT recordings_status_check
    CHECK (status IN ('created', 'uploading', 'finalizing', 'uploaded', 'deletion_pending', 'deleted', 'failed', 'expired', 'cancelled'));

ALTER TABLE recordings
    ALTER COLUMN content_type DROP NOT NULL,
    ALTER COLUMN expected_size DROP NOT NULL,
    ALTER COLUMN expected_sha256 DROP NOT NULL;

ALTER TABLE recordings
    ADD COLUMN recorded_at TIMESTAMPTZ,
    ADD COLUMN content_type_hint TEXT CHECK (content_type_hint IS NULL OR char_length(content_type_hint) <= 128),
    ADD COLUMN client_reference TEXT CHECK (client_reference IS NULL OR char_length(client_reference) <= 128);

CREATE TABLE recording_metadata_idempotency (
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    operation TEXT NOT NULL CHECK (operation = 'recording.create'),
    key_hash BYTEA NOT NULL CHECK (octet_length(key_hash) = 32),
    request_hash BYTEA NOT NULL CHECK (octet_length(request_hash) = 32),
    device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    recording_id UUID NOT NULL REFERENCES recordings(id) ON DELETE RESTRICT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, operation, key_hash)
);

CREATE INDEX recording_metadata_idempotency_recording_id_idx
    ON recording_metadata_idempotency (recording_id);
