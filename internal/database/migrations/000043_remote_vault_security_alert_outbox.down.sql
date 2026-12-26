-- Destructive rollback: this drops alert delivery evidence. Do not run after production alerts have been recorded.
DROP INDEX IF EXISTS remote_vault_security_alert_outbox_delivered_idx;
DROP INDEX IF EXISTS remote_vault_security_alert_outbox_pending_idx;
DROP TABLE IF EXISTS remote_vault_security_alert_outbox;
