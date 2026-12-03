ALTER TABLE users DROP CONSTRAINT users_deletion_state_check;
ALTER TABLE users ADD CONSTRAINT users_deletion_state_check
    CHECK (deletion_state IN ('active','local_cleanup_pending','retention_exception','provider_pending','completed'));

ALTER TABLE account_deletion_requests DROP CONSTRAINT account_deletion_requests_state_check;
ALTER TABLE account_deletion_requests ADD CONSTRAINT account_deletion_requests_state_check
    CHECK (state IN ('local_cleanup_pending','retention_exception','provider_pending','completed'));

CREATE TABLE recording_retention_exceptions (
    id UUID PRIMARY KEY,
    recording_id UUID NOT NULL REFERENCES recordings(id) ON DELETE RESTRICT,
    reason_code TEXT NOT NULL
        CHECK (reason_code IN ('legal_hold','regulatory_retention','investigation')),
    reference_hash CHAR(64) NOT NULL
        CHECK (reference_hash ~ '^[0-9a-f]{64}$'),
    created_by TEXT NOT NULL
        CHECK (length(btrim(created_by)) BETWEEN 1 AND 128),
    expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    released_at TIMESTAMPTZ,
    released_by TEXT CHECK (released_by IS NULL OR length(btrim(released_by)) BETWEEN 1 AND 128),
    release_reason_code TEXT CHECK (release_reason_code IS NULL OR release_reason_code IN ('hold_lifted','expiry_confirmed','superseded','other')),
    CHECK (
        (released_at IS NULL AND released_by IS NULL AND release_reason_code IS NULL)
        OR
        (released_at IS NOT NULL AND released_by IS NOT NULL AND release_reason_code IS NOT NULL)
    )
);

CREATE INDEX recording_retention_exceptions_recording_idx
    ON recording_retention_exceptions(recording_id, expires_at)
    WHERE released_at IS NULL;

CREATE FUNCTION guard_recording_retention_exception() RETURNS trigger AS $$
DECLARE
    recording_status TEXT;
    recording_object_key TEXT;
BEGIN
    SELECT status,object_key INTO recording_status,recording_object_key
        FROM recordings WHERE id=NEW.recording_id FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'retention exception recording does not exist';
    END IF;
    IF recording_status NOT IN ('uploaded','deletion_pending') OR COALESCE(recording_object_key,'')='' THEN
        RAISE EXCEPTION 'retention exceptions require a stored recording that has not been deleted';
    END IF;
    PERFORM 1 FROM recording_cleanup_jobs
        WHERE recording_id=NEW.recording_id ORDER BY id FOR UPDATE;
    IF EXISTS (
        SELECT 1 FROM recording_cleanup_jobs
        WHERE recording_id=NEW.recording_id AND state IN ('running','succeeded')
    ) THEN
        RAISE EXCEPTION 'cannot place a retention exception after cleanup has started';
    END IF;
    IF EXISTS (
        SELECT 1 FROM recordings rec
        JOIN account_deletion_requests d ON d.user_id=rec.user_id
        WHERE rec.id=NEW.recording_id
    ) THEN
        RAISE EXCEPTION 'recording legal holds must be recorded before an account deletion request';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER recording_retention_exception_guard
    BEFORE INSERT ON recording_retention_exceptions
    FOR EACH ROW EXECUTE FUNCTION guard_recording_retention_exception();

CREATE FUNCTION enforce_recording_retention_exception_release() RETURNS trigger AS $$
BEGIN
    IF NEW.recording_id IS DISTINCT FROM OLD.recording_id
        OR NEW.reason_code IS DISTINCT FROM OLD.reason_code
        OR NEW.reference_hash IS DISTINCT FROM OLD.reference_hash
        OR NEW.created_by IS DISTINCT FROM OLD.created_by
        OR NEW.expires_at IS DISTINCT FROM OLD.expires_at
        OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'retention exception evidence is immutable';
    END IF;
    IF OLD.released_at IS NOT NULL
        OR NEW.released_at IS NULL
        OR NEW.released_by IS NULL
        OR NEW.release_reason_code IS NULL THEN
        RAISE EXCEPTION 'retention exception can only be released once';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER recording_retention_exception_release_guard
    BEFORE UPDATE ON recording_retention_exceptions
    FOR EACH ROW EXECUTE FUNCTION enforce_recording_retention_exception_release();

CREATE FUNCTION prevent_recording_retention_exception_delete() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'retention exception evidence is append-only; release it instead of deleting it';
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER recording_retention_exception_delete_guard
    BEFORE DELETE ON recording_retention_exceptions
    FOR EACH ROW EXECUTE FUNCTION prevent_recording_retention_exception_delete();
