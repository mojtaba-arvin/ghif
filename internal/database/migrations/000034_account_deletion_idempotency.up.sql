ALTER TABLE account_deletion_requests
    ADD COLUMN idempotency_key_hash BYTEA
    CHECK (idempotency_key_hash IS NULL OR octet_length(idempotency_key_hash) = 32);
