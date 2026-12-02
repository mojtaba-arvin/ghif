ALTER TABLE users
    ALTER COLUMN phone_e164 DROP NOT NULL,
    ADD COLUMN deletion_state TEXT NOT NULL DEFAULT 'active'
        CHECK (deletion_state IN ('active','local_cleanup_pending','provider_pending','completed')),
    ADD COLUMN deletion_requested_at TIMESTAMPTZ,
    ADD COLUMN deletion_completed_at TIMESTAMPTZ;

CREATE TABLE account_deletion_requests (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL UNIQUE REFERENCES users(id),
    receipt_hash BYTEA NOT NULL UNIQUE CHECK (octet_length(receipt_hash) = 32),
    state TEXT NOT NULL CHECK (state IN ('local_cleanup_pending','provider_pending','completed')),
    requested_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    local_completed_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    last_error_code TEXT
);

CREATE INDEX account_deletion_state_idx
    ON account_deletion_requests(state, requested_at);

CREATE TABLE account_deletion_provider_refs (
    id UUID PRIMARY KEY,
    request_id UUID NOT NULL REFERENCES account_deletion_requests(id) ON DELETE CASCADE,
    provider_session_id UUID NOT NULL,
    state TEXT NOT NULL DEFAULT 'pending'
        CHECK (state IN ('pending','completed','retention_exception')),
    last_error_code TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(request_id, provider_session_id)
);

CREATE INDEX account_deletion_provider_refs_pending_idx
    ON account_deletion_provider_refs(request_id, state);
