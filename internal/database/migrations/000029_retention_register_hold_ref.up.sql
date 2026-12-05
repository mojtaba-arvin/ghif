ALTER TABLE recording_retention_exceptions
    ADD COLUMN register_hold_ref VARCHAR(64)
    CHECK (register_hold_ref IS NULL OR register_hold_ref ~ '^[0-9a-f]{64}$');

CREATE UNIQUE INDEX recording_retention_exceptions_register_hold_ref_idx
    ON recording_retention_exceptions(register_hold_ref)
    WHERE register_hold_ref IS NOT NULL;
