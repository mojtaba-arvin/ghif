# Account deletion and privacy lifecycle

Ghif account deletion is an authenticated, idempotent request followed by durable local cleanup. A request revokes all sessions and devices in the same PostgreSQL transaction, removes outstanding OTP challenges, fences local processing work, and schedules every known recording object and upload-part object through the existing fenced recording cleanup ledger. Processing jobs that may already have reached VoxPipe are retained as provider-erasure dependencies even when the session ID has not yet been persisted.

## Request and status

The client creates a high-entropy receipt token and keeps it as a secret. The receipt is deliberately separate from the user's access token because all access/refresh sessions are revoked as soon as the deletion request commits.

```sh
RECEIPT="$(python3 -c 'import secrets; print(secrets.token_urlsafe(32))')"
curl --fail-with-body -X DELETE http://localhost:8080/v1/account \
  -H "Authorization: Bearer $GHIF_ACCESS_TOKEN" \
  -H "X-Deletion-Receipt: $RECEIPT" \
  -H "Content-Type: application/json" \
  --data '{"confirm":true}'

# This endpoint does not accept a user JWT; the unguessable receipt is its
# sole authorization credential.
curl --fail-with-body http://localhost:8080/v1/account/deletion \
  -H "X-Deletion-Receipt: $RECEIPT"
```

The receipt must be 32 random bytes encoded as unpadded base64url. Store it securely and never include it in logs, telemetry or support tickets. Repeating the DELETE with the same receipt is idempotent. A different receipt for an already-requested deletion receives a conflict.

## States and guarantees

- `local_cleanup_pending`: sessions/devices are revoked, local processing jobs are cancelled, and non-exempt object deletion is being retried through the recording cleanup ledger. The phone identity is retained only until non-exempt local cleanup finishes.
- `retention_exception`: non-exempt local cleanup is complete, but one or more recordings are under an active operator-managed legal/regulatory hold. The phone number is nulled; held recordings remain explicitly counted and are not reported as deleted. Expired or released holds resume the cleanup ledger.
- `provider_pending`: local cleanup is complete and no active local retention exception remains, but one or more VoxPipe ingestion references remain. The phone number is nulled and the account remains unable to authenticate. This is not deletion completion.
- `completed`: local cleanup is complete, no active local retention exception remains and there are no pending provider references.

The status response reports aggregate counts: local recordings remaining, pending storage cleanup, provider erasure references and active retention exceptions. A provider reference may temporarily be keyed by the Ghif processing-job ID while a create request is in flight or its response was lost; the job retains the stable idempotency key needed to reconcile that unknown outcome. It does not expose phone numbers, recording IDs, object keys, provider tokens, legal case references or raw transcript/audio content.

## Independent tombstone register (opt-in)

For deployments that need deletion intent to survive a restore of an older PostgreSQL/object-store pair, configure the independent signed register:

```sh
GHIF_TOMBSTONE_REGISTER_PATH=/var/lib/ghif-independent/tombstones.jsonl
GHIF_TOMBSTONE_SIGNING_PRIVATE_KEY=<base64 Ed25519 seed (32 bytes) or private key (64 bytes)>
GHIF_TOMBSTONE_IDENTIFIER_HMAC_KEY=<base64 secret with at least 32 random bytes>
```

All three settings are required together. Keep both keys in the deployment secret manager. The register directory must be operator-owned, private, durable, outside the database/object-store backup failure domain, and on a filesystem with working POSIX advisory locks and `fsync` semantics. Do not place it inside the paired backup directory or the media bucket.

When configured, account deletion, direct recording deletion and scheduled retention append a signed, hash-linked event and sync it to disk before changing the corresponding database state. Account and recording references are HMAC-derived opaque values; the register does not contain raw IDs, phone numbers, object keys, media, transcripts or receipt secrets. Repeating the same intent is idempotent. If the register cannot be opened, verified or synced, the database transaction is rolled back and the destructive operation fails closed.

A tombstone can remain in the independent register if a later database transaction fails. This is intentional: it preserves the user's deletion intent across a subsequent restore; retrying the same request reuses the same event. Protect and back up the register and signing/HMAC keys independently.

The runtime writer is an opt-in write-before-delete primitive, not a completed restore replay service. Until Ghif #88 delivers and verifies the isolated plan/apply reconciliation command and signed receipt, operators must keep restored ingress and workers disabled and follow the manual reconciliation procedure in [BACKUP_RESTORE.md](BACKUP_RESTORE.md). Without these settings, the legacy local deletion workflow does not provide automatic protection against resurrection from an older backup.

## Provider boundary

The current VoxPipe Consumer API can cancel only non-terminal ingestions. It cannot erase completed source assets, transcript revisions, indexes or derived artifacts. Ghif records known session references and in-flight job references in `account_deletion_provider_refs`. The worker attaches a late-returned session ID to its pre-created deletion reference. It checks the dispatch lease before upload and while streaming (at bounded 256 KiB intervals); once it observes a deletion fence it stops reading/sending further media, skips finalization and best-effort cancels the provider session. A chunk already in flight may have reached the provider before the next check, so this is not provider-side erasure proof. Unknown create outcomes remain pending and can be reconciled using the original stable idempotency key. Ghif remains in `provider_pending` rather than claiming success. VoxPipe #304 local tenant-scoped erasure API is merged and verified; it proves absence from VoxPipe active local storage/database only, not provider-side deletion or backup expiry. Provider-side deletion receipts, backup expiry and retention exceptions remain tracked by VoxPipe #312 and coordinated through Ghif #68. Do not treat cancellation or a local cleanup receipt as provider/backup erasure.

## Data categories and retention

- Upload sessions expire after 24 hours by default (`GHIF_RECORDING_SESSION_TTL`).
- Uploaded audio and its object-store parts use a 90-day default retention window (`GHIF_RECORDING_RETENTION`); the self-hosting operator may configure a different positive duration. An explicit user deletion request schedules asynchronous cleanup immediately.
- Transcript result revisions are local derived data. Ghif deletes them on recording deletion, scheduled retention and account deletion. Result-access audit rows contain no transcript text or audio.
- OTP challenges and refresh/access sessions are removed/revoked in the deletion transaction. Device rows are revoked and anonymized to preserve referential integrity.
- The phone number is nulled after non-exempt local cleanup. Minimal recording, cleanup, processing-job and provider-reference tombstones remain for recovery and idempotency; unresolved provider references have no automatic TTL and must not be purged before reconciliation.
- Historical database/object-store backups are controlled by the operator's backup retention policy. Deleting live data does not retroactively rewrite an existing backup. Restoring a backup taken before deletion can restore older data; the current restore drill does not provide an independent external deletion-tombstone replay guarantee. Treat backup retention/replay as an operator privacy control and do not claim cryptographic erasure from the live cleanup receipt alone.

## Operator-managed legal holds

Ghif has no public legal-hold API or dashboard. A database operator may create a retention exception before cleanup starts. The table stores only a reason code, a SHA-256 hash of the external case/reference, a non-personal operator role and an optional expiry; do not store case documents or personal details in Ghif.

```sql
INSERT INTO recording_retention_exceptions (
  id, recording_id, reason_code, reference_hash, created_by, expires_at
) VALUES (
  '<new-uuid>', '<recording-uuid>', 'legal_hold',
  '<64-character-lowercase-sha256>', 'privacy-operator', NULL
);
```

Allowed reason codes are `legal_hold`, `regulatory_retention` and `investigation`. A null expiry is indefinite. To release a hold:

```sql
UPDATE recording_retention_exceptions
SET released_at = now(),
    released_by = 'privacy-operator',
    release_reason_code = 'hold_lifted'
WHERE id = '<retention-exception-uuid>'
  AND released_at IS NULL;
```

The database guard requires a stored recording and rejects a new hold after an account deletion request, after cleanup has started, or after cleanup has completed. Active holds pause scheduled retention and cleanup, preserve derived transcript results, and mark associated provider references `retention_exception`; the worker stops further upload/finalization without cancelling provider data protected by the hold. Account deletion reports `retention_exception` and a count instead of success. Expiry or release makes pending cleanup eligible again; local cleanup then removes the held result and moves provider references to `pending` for erasure reconciliation. This is an operator-controlled exception, not provider-side erasure or a legal opinion.

## Operator recovery

The existing recording cleanup worker retries storage deletion with a fenced lease and verifies object absence before marking a recording deleted. Inspect `recording_cleanup_jobs.last_error_code` and object-store connectivity when local cleanup remains pending. Do not manually mark jobs succeeded or force the account state to completed. Provider-pending accounts remain blocked until the provider contract is implemented and its erasure status can be reconciled.

No audio, transcript, OTP, access token, refresh token or phone number is copied into the deletion ledger.
