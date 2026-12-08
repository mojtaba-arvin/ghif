UPDATE recording_media_validations
SET declared_duration_ms = COALESCE(verified_duration_ms, 1)
WHERE declared_duration_ms IS NULL;

ALTER TABLE recording_media_validations
    ALTER COLUMN declared_duration_ms SET NOT NULL;
