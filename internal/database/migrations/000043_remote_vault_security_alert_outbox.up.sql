CREATE TABLE remote_vault_security_alert_outbox (
    request_id TEXT NOT NULL CHECK (length(btrim(request_id)) BETWEEN 1 AND 64),
    event_type TEXT NOT NULL CHECK (event_type IN ('receipt_status', 'invalid_receipt')),
    abuse_signal TEXT NOT NULL CHECK (abuse_signal IN (
        'per_ip_limit',
        'per_network_limit',
        'per_receipt_limit',
        'global_limit',
        'adaptive_throttle',
        'distributed_guessing',
        'unusual_polling_volume'
    )),
    occurred_at TIMESTAMPTZ NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    lease_until TIMESTAMPTZ,
    delivered_at TIMESTAMPTZ,
    last_error_code TEXT CHECK (last_error_code IN ('transport_error', 'http_4xx', 'http_5xx', 'delivery_error')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (request_id, event_type, abuse_signal),
    CHECK (delivered_at IS NULL OR lease_until IS NULL)
);

CREATE INDEX remote_vault_security_alert_outbox_pending_idx
    ON remote_vault_security_alert_outbox(next_attempt_at, occurred_at)
    WHERE delivered_at IS NULL;

CREATE INDEX remote_vault_security_alert_outbox_delivered_idx
    ON remote_vault_security_alert_outbox(delivered_at)
    WHERE delivered_at IS NOT NULL;
