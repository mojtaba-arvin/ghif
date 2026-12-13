CREATE TABLE mobile_telemetry_daily_contributions (
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    activity_date DATE NOT NULL,
    platform TEXT NOT NULL CHECK (platform IN ('android', 'ios')),
    app_version TEXT NOT NULL,
    app_opened_at TIMESTAMPTZ[] NOT NULL DEFAULT '{}',
    recording_attempt_started_at TIMESTAMPTZ[] NOT NULL DEFAULT '{}',
    recording_saved_started_at TIMESTAMPTZ[] NOT NULL DEFAULT '{}',
    recording_failed_started_at TIMESTAMPTZ[] NOT NULL DEFAULT '{}',
    push_permission_state TEXT CHECK (push_permission_state IN ('granted', 'denied', 'provisional', 'not_determined')),
    push_permission_occurred_at TIMESTAMPTZ,
    push_permission_received_at TIMESTAMPTZ,
    PRIMARY KEY (user_id, device_id, activity_date, platform, app_version),
    CHECK ((push_permission_state IS NULL) = (push_permission_occurred_at IS NULL)),
    CHECK ((push_permission_state IS NULL) = (push_permission_received_at IS NULL))
);

CREATE INDEX mobile_telemetry_daily_contributions_date_idx
    ON mobile_telemetry_daily_contributions(activity_date);
CREATE INDEX mobile_telemetry_daily_contributions_user_date_idx
    ON mobile_telemetry_daily_contributions(user_id, activity_date);

CREATE TABLE mobile_telemetry_account_activations (
    user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    activated_at TIMESTAMPTZ NOT NULL,
    platform TEXT NOT NULL CHECK (platform IN ('android', 'ios')),
    app_version TEXT NOT NULL
);

CREATE INDEX mobile_telemetry_account_activations_activated_at_idx
    ON mobile_telemetry_account_activations(activated_at, platform, app_version);

CREATE TABLE mobile_telemetry_recording_operations (
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    operation_id UUID NOT NULL,
    started_at TIMESTAMPTZ,
    started_received_at TIMESTAMPTZ,
    terminal_at TIMESTAMPTZ,
    outcome TEXT CHECK (outcome IN ('saved', 'failed')),
    platform TEXT CHECK (platform IN ('android', 'ios')),
    app_version TEXT,
    last_event_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (user_id, device_id, operation_id),
    CHECK ((started_at IS NULL) = (started_received_at IS NULL)),
    CHECK ((started_at IS NULL) OR (platform IS NOT NULL AND app_version IS NOT NULL)),
    CHECK ((terminal_at IS NULL) = (outcome IS NULL))
);

CREATE INDEX mobile_telemetry_recording_operations_retention_idx
    ON mobile_telemetry_recording_operations(last_event_at);
CREATE INDEX mobile_telemetry_recording_operations_started_idx
    ON mobile_telemetry_recording_operations(started_at, platform, app_version)
    WHERE started_at IS NOT NULL;
