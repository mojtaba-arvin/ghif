DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM account_deletion_requests
        WHERE receipt_hash_version = 'hmac-sha256-v1'
    ) THEN
        RAISE EXCEPTION 'cannot roll back receipt HMAC metadata while keyed receipt rows exist';
    END IF;
END $$;

ALTER TABLE account_deletion_requests
    DROP CONSTRAINT IF EXISTS account_deletion_receipt_key_id_check,
    DROP COLUMN IF EXISTS receipt_hash_key_id,
    DROP COLUMN IF EXISTS receipt_hash_version;
