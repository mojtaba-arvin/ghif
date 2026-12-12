ALTER TABLE account_deletion_requests
    DROP CONSTRAINT IF EXISTS account_deletion_receipt_key_id_check,
    DROP COLUMN IF EXISTS receipt_hash_key_id,
    DROP COLUMN IF EXISTS receipt_hash_version;
