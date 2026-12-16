-- Keep reopened recordings deletion_pending if this migration is rolled back.
-- Removing the ledger must never restore an unverified deleted state.
DROP TABLE recording_provider_erasure_jobs;
