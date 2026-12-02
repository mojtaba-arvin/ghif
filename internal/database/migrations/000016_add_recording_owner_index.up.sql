CREATE INDEX recordings_owner_created_idx ON recordings(user_id,device_id,created_at DESC);
