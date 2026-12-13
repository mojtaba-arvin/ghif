DO $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM remote_vault_security_events
    ) THEN
        RAISE EXCEPTION 'cannot roll back remote vault abuse controls while security events remain';
    END IF;
    IF EXISTS (
        SELECT 1
        FROM remote_vault_receipt_rate_limits
        WHERE bucket_type NOT IN ('status_ip', 'status_receipt', 'invalid_ip')
           OR failure_streak > 0
           OR blocked_until IS NOT NULL
    ) THEN
        RAISE EXCEPTION 'cannot roll back remote vault abuse controls while network/global buckets or active adaptive blocks exist';
    END IF;
END
$$;

DROP INDEX IF EXISTS remote_vault_security_events_created_at_idx;
DROP TABLE IF EXISTS remote_vault_security_events;
DROP INDEX IF EXISTS remote_vault_receipt_rate_limits_updated_at_idx;

ALTER TABLE remote_vault_receipt_rate_limits
    DROP COLUMN IF EXISTS blocked_until,
    DROP COLUMN IF EXISTS failure_streak;

ALTER TABLE remote_vault_receipt_rate_limits
    DROP CONSTRAINT remote_vault_receipt_rate_limits_bucket_type_check;

ALTER TABLE remote_vault_receipt_rate_limits
    ADD CONSTRAINT remote_vault_receipt_rate_limits_bucket_type_check
    CHECK (bucket_type IN ('status_ip', 'status_receipt', 'invalid_ip'));
