CREATE TABLE recording_provider_erasure_jobs (
    id UUID PRIMARY KEY,
    recording_id UUID NOT NULL REFERENCES recordings(id) ON DELETE RESTRICT,
    processing_job_id UUID NOT NULL REFERENCES processing_jobs(id) ON DELETE RESTRICT,
    provider_session_id UUID,
    provider_erasure_id UUID UNIQUE,
    erasure_idempotency_key TEXT NOT NULL UNIQUE,
    state TEXT NOT NULL DEFAULT 'pending'
        CHECK (state IN ('pending','running','completed','failed')),
    provider_local_state TEXT NOT NULL DEFAULT 'unknown'
        CHECK (provider_local_state IN ('unknown','accepted','in_progress','held','completed','failed')),
    provider_end_to_end_state TEXT NOT NULL DEFAULT 'pending'
        CHECK (provider_end_to_end_state IN ('pending','completed','retention_exception','failed')),
    provider_state TEXT NOT NULL DEFAULT 'unknown'
        CHECK (provider_state IN ('unknown','pending','not_required','policy_opt_out_requested','verified_deleted','failed','unsupported','retained_by_policy')),
    backup_retention_state TEXT NOT NULL DEFAULT 'unknown'
        CHECK (backup_retention_state IN ('unknown','pending','expired','retained_by_policy','failed','not_required')),
    legal_hold_state TEXT NOT NULL DEFAULT 'unknown'
        CHECK (legal_hold_state IN ('unknown','active','released','expired','not_required')),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    lease_token UUID,
    lease_until TIMESTAMPTZ,
    last_error_code TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at TIMESTAMPTZ,
    UNIQUE (processing_job_id),
    CHECK (provider_erasure_id IS NULL OR provider_session_id IS NOT NULL),
    CHECK (state <> 'completed' OR (provider_local_state='completed' AND provider_erasure_id IS NOT NULL AND completed_at IS NOT NULL)),
    CHECK (state <> 'failed' OR last_error_code IS NOT NULL),
    CHECK (
        (state='running' AND lease_token IS NOT NULL AND lease_until IS NOT NULL)
        OR (state<>'running' AND lease_token IS NULL AND lease_until IS NULL)
    )
);

CREATE INDEX recording_provider_erasure_jobs_due_idx
    ON recording_provider_erasure_jobs(state, next_attempt_at, created_at);

CREATE INDEX recording_provider_erasure_jobs_recording_idx
    ON recording_provider_erasure_jobs(recording_id, state);
