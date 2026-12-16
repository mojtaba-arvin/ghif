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


-- Reconcile legacy deletions that were marked complete before VoxPipe local
-- erasure was available. Reopen them until the new local erasure receipt lands.
INSERT INTO recording_provider_erasure_jobs(
    id,recording_id,processing_job_id,provider_session_id,erasure_idempotency_key
)
SELECT gen_random_uuid(),j.recording_id,j.id,j.provider_session_id,'ghif-erasure:' || j.id::text
FROM processing_jobs j
JOIN recordings r ON r.id=j.recording_id
WHERE j.provider='voxpipe'
    AND (j.provider_session_id IS NOT NULL OR j.attempts>0)
    AND r.status IN ('deletion_pending','deleted')
ON CONFLICT(processing_job_id) DO NOTHING;

UPDATE recordings r
SET status='deletion_pending',deleted_at=NULL,updated_at=now()
WHERE r.status='deleted'
    AND EXISTS (
        SELECT 1 FROM recording_provider_erasure_jobs e
        WHERE e.recording_id=r.id AND e.state<>'completed'
    );

INSERT INTO recording_cleanup_jobs(id,object_key,recording_id,state)
SELECT gen_random_uuid(),r.object_key,r.id,'pending'
FROM recordings r
WHERE r.status='deletion_pending' AND r.object_key IS NOT NULL AND r.object_key<>''
    AND NOT EXISTS (
        SELECT 1 FROM recording_cleanup_jobs j WHERE j.object_key=r.object_key
    )
ON CONFLICT(object_key) DO NOTHING;

INSERT INTO recording_cleanup_jobs(id,object_key,recording_id,part_id,state)
SELECT gen_random_uuid(),p.object_key,u.recording_id,p.id,'pending'
FROM upload_parts p
JOIN upload_sessions u ON u.id=p.session_id
JOIN recordings r ON r.id=u.recording_id
WHERE r.status='deletion_pending' AND p.status IN ('pending','stored','failed')
ON CONFLICT(object_key) DO NOTHING;

UPDATE upload_parts p
SET status='cleanup_pending'
FROM upload_sessions u
JOIN recordings r ON r.id=u.recording_id
WHERE p.session_id=u.id AND r.status='deletion_pending'
    AND p.status IN ('pending','stored','failed');

UPDATE account_deletion_requests d
SET state='local_cleanup_pending',local_completed_at=NULL,completed_at=NULL,updated_at=now()
WHERE d.state IN ('provider_pending','completed')
    AND EXISTS (
        SELECT 1 FROM recordings r
        JOIN recording_provider_erasure_jobs e ON e.recording_id=r.id
        WHERE r.user_id=d.user_id AND r.status='deletion_pending' AND e.state<>'completed'
    );

UPDATE users u
SET deletion_state='local_cleanup_pending',deletion_completed_at=NULL,updated_at=now()
FROM account_deletion_requests d
WHERE d.user_id=u.id AND d.state='local_cleanup_pending'
    AND u.deletion_state IN ('provider_pending','completed');
