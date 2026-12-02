CREATE TABLE recording_events (
    id UUID PRIMARY KEY,
    recording_id UUID NOT NULL REFERENCES recordings(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id),
    device_id UUID NOT NULL REFERENCES devices(id),
    sequence_no BIGINT NOT NULL CHECK (sequence_no > 0),
    event_type TEXT NOT NULL CHECK (event_type IN ('created','finalizing','uploaded','failed','cancelled','expired','deletion_requested','deleted')),
    from_status TEXT,
    to_status TEXT NOT NULL,
    actor_type TEXT NOT NULL CHECK (actor_type IN ('user','system')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(recording_id,sequence_no)
);
