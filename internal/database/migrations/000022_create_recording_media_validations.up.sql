CREATE TABLE recording_media_validations (
    recording_id UUID PRIMARY KEY REFERENCES recordings(id) ON DELETE CASCADE,
    state TEXT NOT NULL CHECK (state IN ('accepted','rejected')),
    declared_content_type TEXT NOT NULL,
    declared_duration_ms BIGINT NOT NULL CHECK (declared_duration_ms > 0),
    verified_content_type TEXT,
    container_format TEXT,
    codec TEXT,
    sample_rate INTEGER,
    channels SMALLINT,
    bits_per_sample SMALLINT,
    verified_duration_ms BIGINT,
    data_bytes BIGINT,
    metadata_bytes BIGINT,
    content_type_mismatch BOOLEAN NOT NULL DEFAULT false,
    duration_mismatch BOOLEAN NOT NULL DEFAULT false,
    error_code TEXT,
    validated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (
        (state = 'accepted' AND verified_content_type IS NOT NULL AND container_format IS NOT NULL
            AND codec IS NOT NULL AND sample_rate > 0 AND channels > 0 AND bits_per_sample > 0
            AND verified_duration_ms > 0 AND data_bytes > 0 AND error_code IS NULL)
        OR
        (state = 'rejected' AND error_code IS NOT NULL)
    )
);

CREATE INDEX recording_media_validations_state_idx
    ON recording_media_validations(state, validated_at DESC);
