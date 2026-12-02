CREATE TABLE recording_cleanup_jobs (
    id UUID PRIMARY KEY,
    object_key TEXT NOT NULL UNIQUE,
    recording_id UUID REFERENCES recordings(id) ON DELETE SET NULL,
    part_id UUID REFERENCES upload_parts(id) ON DELETE SET NULL,
    state TEXT NOT NULL CHECK (state IN ('pending','running','succeeded')),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    lease_until TIMESTAMPTZ,
    lease_token UUID,
    last_error_code TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
