ALTER TABLE remote_vault_receipt_rate_limits
    DROP CONSTRAINT remote_vault_receipt_rate_limits_bucket_type_check;

ALTER TABLE remote_vault_receipt_rate_limits
    ADD CONSTRAINT remote_vault_receipt_rate_limits_bucket_type_check
    CHECK (bucket_type IN (
        'status_ip',
        'status_receipt',
        'status_network',
        'status_global',
        'invalid_ip',
        'invalid_network',
        'invalid_global'
    ));

ALTER TABLE remote_vault_receipt_rate_limits
    ADD COLUMN failure_streak SMALLINT NOT NULL DEFAULT 0
        CHECK (failure_streak BETWEEN 0 AND 5),
    ADD COLUMN blocked_until TIMESTAMPTZ;

CREATE INDEX remote_vault_receipt_rate_limits_updated_at_idx
    ON remote_vault_receipt_rate_limits(updated_at);

CREATE TABLE remote_vault_security_events (
    request_id TEXT NOT NULL CHECK (length(btrim(request_id)) BETWEEN 1 AND 64),
    event_type TEXT NOT NULL CHECK (event_type IN ('receipt_status', 'invalid_receipt')),
    outcome TEXT NOT NULL CHECK (outcome IN ('allowed', 'rejected', 'rate_limited', 'alert')),
    abuse_signal TEXT NOT NULL CHECK (abuse_signal IN (
        'none',
        'invalid_receipt',
        'per_ip_limit',
        'per_network_limit',
        'per_receipt_limit',
        'global_limit',
        'adaptive_throttle',
        'distributed_guessing',
        'unusual_polling_volume'
    )),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (request_id, event_type, abuse_signal)
);

CREATE INDEX remote_vault_security_events_created_at_idx
    ON remote_vault_security_events(created_at);
