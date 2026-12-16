CREATE TABLE push_token_registrations (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    provider TEXT NOT NULL CHECK (provider IN ('apns', 'fcm')),
    platform TEXT NOT NULL CHECK (platform IN ('ios', 'android')),
    token_ciphertext BYTEA NOT NULL,
    token_hash BYTEA NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    revoked_at TIMESTAMPTZ,
    UNIQUE (user_id, device_id, provider),
    CHECK ((provider <> 'apns') OR platform = 'ios')
);

CREATE INDEX push_token_registrations_active_device_idx
    ON push_token_registrations(user_id, device_id)
    WHERE revoked_at IS NULL;

CREATE FUNCTION revoke_device_push_tokens() RETURNS trigger AS $$
BEGIN
    IF NEW.revoked_at IS NOT NULL AND OLD.revoked_at IS NULL THEN
        UPDATE push_token_registrations
        SET revoked_at = COALESCE(NEW.revoked_at, now()), updated_at = now()
        WHERE device_id = NEW.id AND revoked_at IS NULL;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER devices_revoke_push_tokens
AFTER UPDATE OF revoked_at ON devices
FOR EACH ROW EXECUTE FUNCTION revoke_device_push_tokens();
