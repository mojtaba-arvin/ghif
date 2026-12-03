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
