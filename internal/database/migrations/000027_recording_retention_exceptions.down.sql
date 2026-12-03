DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM recording_retention_exceptions)
        OR EXISTS (SELECT 1 FROM account_deletion_requests WHERE state='retention_exception')
        OR EXISTS (SELECT 1 FROM account_deletion_provider_refs WHERE state='retention_exception')
        OR EXISTS (SELECT 1 FROM users WHERE deletion_state='retention_exception') THEN
        RAISE EXCEPTION 'cannot roll back while retention exception evidence or states exist';
    END IF;
END;
$$;

DROP TRIGGER recording_retention_exception_delete_guard ON recording_retention_exceptions;
DROP FUNCTION prevent_recording_retention_exception_delete();
DROP TRIGGER recording_retention_exception_release_guard ON recording_retention_exceptions;
DROP FUNCTION enforce_recording_retention_exception_release();
DROP TRIGGER recording_retention_exception_guard ON recording_retention_exceptions;
DROP FUNCTION guard_recording_retention_exception();
DROP TABLE recording_retention_exceptions;

ALTER TABLE account_deletion_requests DROP CONSTRAINT account_deletion_requests_state_check;
ALTER TABLE account_deletion_requests ADD CONSTRAINT account_deletion_requests_state_check
    CHECK (state IN ('local_cleanup_pending','provider_pending','completed'));

ALTER TABLE users DROP CONSTRAINT users_deletion_state_check;
ALTER TABLE users ADD CONSTRAINT users_deletion_state_check
    CHECK (deletion_state IN ('active','local_cleanup_pending','provider_pending','completed'));
