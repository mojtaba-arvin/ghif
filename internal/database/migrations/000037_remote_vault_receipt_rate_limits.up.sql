-- Store only HMAC-derived identifiers for bounded receipt abuse counters.
-- No raw receipt, IP address, token, or account identifier is persisted.
CREATE TABLE remote_vault_receipt_rate_limits (
    bucket_type TEXT NOT NULL CHECK (bucket_type IN ('status_ip', 'status_receipt', 'invalid_ip')),
    bucket_key BYTEA NOT NULL CHECK (octet_length(bucket_key) = 32),
    window_started_at TIMESTAMPTZ NOT NULL,
    request_count INTEGER NOT NULL CHECK (request_count >= 1),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (bucket_type, bucket_key)
);

CREATE INDEX remote_vault_receipt_rate_limits_updated_at_idx
    ON remote_vault_receipt_rate_limits(updated_at);
