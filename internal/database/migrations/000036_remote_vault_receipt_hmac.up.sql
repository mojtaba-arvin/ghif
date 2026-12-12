ALTER TABLE account_deletion_requests
    ADD COLUMN receipt_hash_version TEXT NOT NULL DEFAULT 'sha256-v0'
        CHECK (receipt_hash_version IN ('sha256-v0','hmac-sha256-v1')),
    ADD COLUMN receipt_hash_key_id TEXT;

ALTER TABLE account_deletion_requests
    ADD CONSTRAINT account_deletion_receipt_key_id_check
    CHECK (
        (receipt_hash_version = 'sha256-v0' AND receipt_hash_key_id IS NULL)
        OR
        (receipt_hash_version = 'hmac-sha256-v1' AND receipt_hash_key_id IS NOT NULL
            AND length(receipt_hash_key_id) BETWEEN 1 AND 32)
    );
