ALTER TABLE account_deletion_provider_refs
    DROP CONSTRAINT account_deletion_provider_refs_target_check,
    DROP CONSTRAINT account_deletion_provider_refs_job_unique,
    DROP COLUMN processing_job_id,
    ALTER COLUMN provider_session_id SET NOT NULL;
