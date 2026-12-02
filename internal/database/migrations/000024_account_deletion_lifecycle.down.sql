-- Erased phone numbers cannot be restored. Assign a unique non-routable tombstone
-- value before restoring the historical NOT NULL constraint.
UPDATE users
SET phone_e164 = '+999' || substr(replace(id::text,'-',''),1,12)
WHERE phone_e164 IS NULL;

DROP TABLE IF EXISTS account_deletion_provider_refs;
DROP TABLE IF EXISTS account_deletion_requests;
ALTER TABLE users
    DROP COLUMN IF EXISTS deletion_completed_at,
    DROP COLUMN IF EXISTS deletion_requested_at,
    DROP COLUMN IF EXISTS deletion_state;
ALTER TABLE users ALTER COLUMN phone_e164 SET NOT NULL;
