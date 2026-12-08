CREATE TABLE recording_upload_completions (
    upload_session_id UUID PRIMARY KEY REFERENCES upload_sessions(id) ON DELETE CASCADE,
    idempotency_key_hash BYTEA NOT NULL CHECK (octet_length(idempotency_key_hash) = 32),
    requested_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

