CREATE TABLE recordings (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id),
    device_id UUID NOT NULL REFERENCES devices(id),
    status TEXT NOT NULL CHECK (status IN ('uploading','finalizing','uploaded','deletion_pending','deleted','failed','expired','cancelled')),
    content_type TEXT NOT NULL,
    expected_size BIGINT NOT NULL CHECK (expected_size > 0),
    actual_size BIGINT,
    expected_sha256 CHAR(64) NOT NULL,
    sha256_hex CHAR(64),
    object_key TEXT UNIQUE,
    duration_ms BIGINT,
    etag TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    uploaded_at TIMESTAMPTZ,
    deleted_at TIMESTAMPTZ
);
