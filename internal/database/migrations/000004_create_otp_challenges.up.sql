CREATE TABLE otp_challenges (
    id UUID PRIMARY KEY,
    phone_e164 TEXT NOT NULL,
    verifier_hash BYTEA NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    resend_after TIMESTAMPTZ NOT NULL,
    attempts SMALLINT NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    max_attempts SMALLINT NOT NULL CHECK (max_attempts > 0),
    consumed_at TIMESTAMPTZ,
    delivery_failed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
