CREATE TABLE processing_results (
    id UUID PRIMARY KEY,
    job_id UUID NOT NULL UNIQUE REFERENCES processing_jobs(id) ON DELETE CASCADE,
    recording_id UUID NOT NULL REFERENCES recordings(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id),
    device_id UUID NOT NULL REFERENCES devices(id),
    provider_session_id UUID NOT NULL,
    transcript_id UUID NOT NULL,
    transcript_revision INTEGER NOT NULL CHECK (transcript_revision >= 1),
    asset_id UUID NOT NULL,
    schema_version TEXT NOT NULL CHECK (schema_version = '1.0.0'),
    language TEXT NOT NULL CHECK (length(language) BETWEEN 2 AND 35),
    provider TEXT NOT NULL CHECK (length(provider) BETWEEN 1 AND 128),
    model TEXT NOT NULL CHECK (length(model) BETWEEN 1 AND 256),
    model_version TEXT,
    audio_sha256 CHAR(64) NOT NULL CHECK (audio_sha256 ~ '^[a-f0-9]{64}$'),
    generated_at TIMESTAMPTZ NOT NULL,
    segment_count INTEGER NOT NULL CHECK (segment_count BETWEEN 0 AND 10000),
    result_json JSONB NOT NULL CHECK (octet_length(result_json::text) <= 16777216),
    result_sha256 CHAR(64) NOT NULL CHECK (result_sha256 ~ '^[a-f0-9]{64}$'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX processing_results_owner_idx
    ON processing_results(user_id, device_id, recording_id, created_at DESC);

CREATE TABLE processing_result_access_events (
    id UUID PRIMARY KEY,
    result_id UUID REFERENCES processing_results(id) ON DELETE SET NULL,
    recording_id UUID REFERENCES recordings(id) ON DELETE SET NULL,
    user_id UUID REFERENCES users(id) ON DELETE SET NULL,
    device_id UUID REFERENCES devices(id) ON DELETE SET NULL,
    request_id UUID NOT NULL,
    accessed_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX processing_result_access_events_owner_idx
    ON processing_result_access_events(user_id, device_id, accessed_at DESC);


CREATE FUNCTION prevent_processing_result_update() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'processing result revisions are immutable';
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER processing_results_no_update
BEFORE UPDATE ON processing_results
FOR EACH ROW EXECUTE FUNCTION prevent_processing_result_update();
