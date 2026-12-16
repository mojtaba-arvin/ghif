CREATE TABLE push_deliveries (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    provider TEXT NOT NULL CHECK (provider IN ('apns', 'fcm')),
    idempotency_key TEXT NOT NULL CHECK (length(idempotency_key) BETWEEN 8 AND 128),
    notification JSONB NOT NULL CHECK (
        jsonb_typeof(notification) = 'object'
        AND notification ? 'category'
        AND notification->>'category' IN ('recording_ready', 'recording_failed', 'account_security', 'generic')
        AND (NOT (notification ? 'resource_id') OR jsonb_typeof(notification->'resource_id') = 'string')
        AND (notification - 'category' - 'resource_id') = '{}'::jsonb
    ),
    payload_hash BYTEA NOT NULL CHECK (octet_length(payload_hash) = 32),
    state TEXT NOT NULL DEFAULT 'queued' CHECK (
        state IN ('queued', 'submitted', 'provider_accepted', 'delivered',
            'retryable_failure', 'permanent_failure', 'unregistered', 'unknown')
    ),
    provider_message_id TEXT,
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    max_attempts INTEGER NOT NULL DEFAULT 8 CHECK (max_attempts BETWEEN 1 AND 20),
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    lease_owner TEXT,
    lease_token TEXT,
    lease_until TIMESTAMPTZ,
    last_error_code TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, device_id, provider, idempotency_key),
    CHECK (
        (lease_owner IS NULL AND lease_token IS NULL AND lease_until IS NULL)
        OR (lease_owner IS NOT NULL AND lease_token IS NOT NULL AND lease_until IS NOT NULL)
    ),
    CHECK ((state = 'submitted') = (lease_token IS NOT NULL)),
    CHECK (state NOT IN ('provider_accepted', 'delivered') OR provider_message_id IS NOT NULL)
);

CREATE INDEX push_deliveries_claim_idx
    ON push_deliveries(next_attempt_at, created_at)
    WHERE state IN ('queued', 'retryable_failure', 'submitted');

CREATE INDEX push_deliveries_device_idx
    ON push_deliveries(user_id, device_id, created_at DESC);

CREATE TABLE push_delivery_receipts (
    id UUID PRIMARY KEY,
    provider TEXT NOT NULL CHECK (provider IN ('apns', 'fcm')),
    event_id TEXT NOT NULL CHECK (length(event_id) BETWEEN 1 AND 256),
    delivery_id UUID NOT NULL REFERENCES push_deliveries(id) ON DELETE CASCADE,
    provider_message_id TEXT NOT NULL CHECK (length(provider_message_id) BETWEEN 1 AND 256),
    state TEXT NOT NULL CHECK (state IN ('delivered', 'permanent_failure', 'unregistered', 'unknown')),
    occurred_at TIMESTAMPTZ NOT NULL,
    payload_hash BYTEA NOT NULL CHECK (octet_length(payload_hash) = 32),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (provider, event_id)
);

CREATE INDEX push_delivery_receipts_delivery_idx
    ON push_delivery_receipts(delivery_id, provider_message_id, occurred_at DESC);
