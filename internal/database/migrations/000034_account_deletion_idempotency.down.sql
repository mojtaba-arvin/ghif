ALTER TABLE account_deletion_requests
    DROP COLUMN IF EXISTS idempotency_key_hash;
