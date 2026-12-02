CREATE TABLE processing_jobs (
    id UUID PRIMARY KEY,
    recording_id UUID NOT NULL REFERENCES recordings(id),
    workflow_version INTEGER NOT NULL CHECK (workflow_version > 0),
    provider TEXT NOT NULL CHECK (provider <> '' AND length(provider) <= 32),
    state TEXT NOT NULL CHECK (state IN (
        'queued','dispatching','processing','retryable_failure','terminal_failure',
        'succeeded','cancel_requested','cancelled'
    )),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    max_attempts INTEGER NOT NULL DEFAULT 5 CHECK (max_attempts BETWEEN 1 AND 20),
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    lease_until TIMESTAMPTZ,
    lease_token UUID,
    provider_idempotency_key TEXT,
    provider_session_id UUID,
    provider_job_id UUID,
    last_error_code TEXT,
    cancel_requested BOOLEAN NOT NULL DEFAULT FALSE,
    started_at TIMESTAMPTZ,
    deadline_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(recording_id, workflow_version)
);

CREATE UNIQUE INDEX processing_jobs_provider_session_idx
    ON processing_jobs(provider, provider_session_id)
    WHERE provider_session_id IS NOT NULL;
CREATE UNIQUE INDEX processing_jobs_provider_job_idx
    ON processing_jobs(provider, provider_job_id)
    WHERE provider_job_id IS NOT NULL;
CREATE INDEX processing_jobs_due_idx
    ON processing_jobs(state, next_attempt_at, created_at);
CREATE INDEX processing_jobs_lease_idx
    ON processing_jobs(lease_until)
    WHERE state IN ('dispatching','processing','cancel_requested');

CREATE TABLE processing_outbox (
    id UUID PRIMARY KEY,
    job_id UUID NOT NULL REFERENCES processing_jobs(id) ON DELETE CASCADE,
    attempt_no INTEGER NOT NULL CHECK (attempt_no > 0),
    event_type TEXT NOT NULL CHECK (event_type = 'process_recording'),
    state TEXT NOT NULL CHECK (state IN ('pending','delivered','cancelled')),
    available_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    delivered_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(job_id, attempt_no)
);
CREATE INDEX processing_outbox_pending_idx
    ON processing_outbox(available_at, created_at)
    WHERE state = 'pending';
