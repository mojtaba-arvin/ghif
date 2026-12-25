DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM remote_vault_security_alert_outbox
    ) THEN
        RAISE EXCEPTION 'cannot remove Remote Vault security alert delivery while delivery evidence remains';
    END IF;
END;
$;

DROP INDEX IF EXISTS remote_vault_security_alert_outbox_delivered_idx;
DROP INDEX IF EXISTS remote_vault_security_alert_outbox_pending_idx;
DROP TABLE IF EXISTS remote_vault_security_alert_outbox;
