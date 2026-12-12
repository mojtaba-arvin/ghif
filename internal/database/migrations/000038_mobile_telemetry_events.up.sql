CREATE TABLE mobile_telemetry_events (
    event_id UUID NOT NULL,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    sequence BIGINT NOT NULL CHECK (sequence BETWEEN 1 AND 9007199254740991),
    event_type TEXT NOT NULL CHECK (event_type IN (
        'app_opened', 'recording_started', 'recording_saved',
        'recording_failed', 'push_permission_changed'
    )),
    occurred_at TIMESTAMPTZ NOT NULL,
    received_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    app_version TEXT NOT NULL,
    platform TEXT NOT NULL CHECK (platform IN ('android', 'ios')),
    operation_id UUID,
    properties JSONB NOT NULL,
    payload_hash BYTEA NOT NULL CHECK (octet_length(payload_hash) = 32),
    PRIMARY KEY (user_id, device_id, event_id),
    UNIQUE (device_id, sequence)
);

CREATE INDEX mobile_telemetry_events_received_at_idx
    ON mobile_telemetry_events(received_at);
CREATE INDEX mobile_telemetry_events_user_received_at_idx
    ON mobile_telemetry_events(user_id, received_at);
CREATE INDEX mobile_telemetry_events_device_received_at_idx
    ON mobile_telemetry_events(device_id, received_at);
CREATE INDEX mobile_telemetry_events_reporting_idx
    ON mobile_telemetry_events(received_at, platform, app_version, event_type);
