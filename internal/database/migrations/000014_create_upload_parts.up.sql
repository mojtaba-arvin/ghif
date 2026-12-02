CREATE TABLE upload_parts (
    id UUID PRIMARY KEY,
    session_id UUID NOT NULL REFERENCES upload_sessions(id) ON DELETE CASCADE,
    part_number INTEGER NOT NULL CHECK (part_number > 0),
    object_key TEXT NOT NULL UNIQUE,
    expected_size BIGINT NOT NULL CHECK (expected_size > 0),
    actual_size BIGINT,
    sha256_hex CHAR(64) NOT NULL,
    etag TEXT,
    status TEXT NOT NULL CHECK (status IN ('pending','stored','cleanup_pending','deleted','failed')),
    operation_id UUID NOT NULL,
    lease_until TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(session_id,part_number)
);
