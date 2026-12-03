ALTER TABLE account_deletion_provider_refs
    ALTER COLUMN provider_session_id DROP NOT NULL,
    ADD COLUMN processing_job_id UUID REFERENCES processing_jobs(id) ON DELETE RESTRICT,
    ADD CONSTRAINT account_deletion_provider_refs_job_unique
        UNIQUE (request_id, processing_job_id),
    ADD CONSTRAINT account_deletion_provider_refs_target_check
        CHECK (provider_session_id IS NOT NULL OR processing_job_id IS NOT NULL);
