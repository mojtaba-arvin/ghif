DROP INDEX IF EXISTS recording_retention_exceptions_register_hold_ref_idx;

ALTER TABLE recording_retention_exceptions
    DROP COLUMN IF EXISTS register_hold_ref;
