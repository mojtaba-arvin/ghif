DROP TRIGGER IF EXISTS devices_revoke_push_tokens ON devices;
DROP FUNCTION IF EXISTS revoke_device_push_tokens();
DROP TABLE IF EXISTS push_token_registrations;
