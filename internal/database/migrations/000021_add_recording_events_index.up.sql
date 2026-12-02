CREATE INDEX recording_events_user_created_idx ON recording_events(user_id,device_id,created_at DESC);
