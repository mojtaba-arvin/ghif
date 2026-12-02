CREATE TABLE processing_jobs (
    id UUID PRIMARY KEY,
    recording_id UUID NOT NULL REFERENCES recordings(id) ON DELETE CASCADE,
    workflow_version TEXT NOT NULL CHECK (length(workflow_version) BETWEEN 1 AND 64),
    provider TEXT NOT NULL CHECK (provider IN ('voxpipe')),
    state TEXT NOT NULL CHECK (state IN ('queued','dispatching','processing','retryable_failure','terminal_failure','succeeded','cancelled')),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    max_attempts INTEGER NOT NULL DEFAULT 5 CHECK (max_attempts BETWEEN 1 AND 20),
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    lease_token UUID,
    lease_until TIMESTAMPTZ,
    idempotency_key TEXT NOT NULL UNIQUE,
    provider_session_id UUID,
    provider_job_id UUID,
    last_error_code TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    CHECK (attempts <= max_attempts),
    CHECK ((lease_token IS NULL) = (lease_until IS NULL)),
    UNIQUE(recording_id, workflow_version)
);

CREATE INDEX processing_jobs_poll_idx
    ON processing_jobs(state, next_attempt_at, lease_until);

CREATE TABLE processing_outbox (
    id UUID PRIMARY KEY,
    job_id UUID NOT NULL UNIQUE REFERENCES processing_jobs(id) ON DELETE CASCADE,
    state TEXT NOT NULL CHECK (state IN ('pending','leased','dispatched','completed')),
    available_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    lease_token UUID,
    lease_until TIMESTAMPTZ,
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((state = 'leased') = (lease_token IS NOT NULL AND lease_until IS NOT NULL))
);

CREATE INDEX processing_outbox_claim_idx
    ON processing_outbox(state, available_at, lease_until);
