DROP TABLE IF EXISTS account_deletion_provider_refs;
DROP TABLE IF EXISTS account_deletion_requests;
ALTER TABLE users
    DROP COLUMN IF EXISTS deletion_completed_at,
    DROP COLUMN IF EXISTS deletion_requested_at,
    DROP COLUMN IF EXISTS deletion_state;
ALTER TABLE users ALTER COLUMN phone_e164 SET NOT NULL;
