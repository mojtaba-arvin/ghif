# Deletion tombstone reconciliation after restore

Status: partial implementation for Ghif #88. The signed append-only register, opaque HMAC references, verification CLI, write-before-delete deletion hooks, operator hold lifecycle (#111), schema-v2 hold evidence metadata (#121), read-only restore plan (#115), signed receipt log and receipt-verification CLI are implemented. The #116 work adds a fail-closed idempotent apply coordinator, current-register-head receipt verifier and API/worker startup gate. A concrete PostgreSQL/MinIO target, operator apply command and the pre-deletion restore drill (#117) remain outstanding; this document does not claim end-to-end restore replay.

## Problem and safety boundary

A paired PostgreSQL/object-store backup is a point-in-time snapshot. If an account or recording is deleted after the snapshot, restoring that older pair can resurrect identity metadata, audio, transcript results and processing references. The current operator deletion register is a manual recovery control, not a replay protocol.

A tombstone source must survive independently of the database and object-store snapshot being restored. A table in the restored PostgreSQL database, an object in the restored media bucket, or a file included in the same backup set is not an independent source. A local file is acceptable only when the operator deliberately stores and protects it outside the backup failure domain and verifies it during recovery.

The restore environment must remain isolated, with ingress and all processing workers disabled, until the tombstone stream has been authenticated, replayed and verified.

## Proposed architecture

### 1. Append-only external event register

Define a versioned, append-only register with a monotonic sequence and a hash-linked event chain. Each event contains:

- schema_version, sequence, event_id, previous_event_hash, event_hash and created_at.
- event_type: account_deleted, recording_deleted, retention_hold_created or retention_hold_released.
- Opaque keyed identifiers for the affected account, recording or hold. Derive these with HMAC-SHA-256 from the canonical UUID and a domain-separated key; never store phone numbers, access/refresh tokens, receipt secrets, audio, transcript text, object keys or external legal-case identifiers.
- A minimal reason code, optional expiry, and for hold events only the validated SHA-256 external-reference hash and finite operator role. Never store the raw case reference or person identity. New events use schema v2; existing v1 events remain verifiable.
- An Ed25519 signature over the canonical event bytes.

Persist the opaque hold reference in `recording_retention_exceptions.register_hold_ref`; this stable register identity survives regeneration of a local row UUID during restore. The tombstone-register signing private key and identifier HMAC key are operator-managed secrets kept outside Ghif's database/object-store backup set. The restore environment receives only the register verification public key and matching identifier HMAC key through its secret manager. The restore receipt uses a domain-separated Ed25519 key derived in memory from the identifier HMAC key; the original register signing private key is never required by the restore CLI, API or worker. API and worker derive the same receipt verification public key from the HMAC key. The register public key remains dedicated to verifying the external signed register. Key rotation must retain verification capability for every still-retained event. The event register must support immutable/versioned retention or an equivalent append-only guarantee in a separate failure domain.

### 2. Write-before-delete rule

A deletion request is not allowed to become externally irreversible until its tombstone has been durably appended and acknowledged by the independent register. If the register is unavailable, the operation must remain visibly pending and must not report deletion completion. The register append uses a stable event ID so retries cannot create conflicting duplicate deletion events.

The live deletion workflow then continues to use Ghif's existing local cleanup ledger and VoxPipe provider-reference lifecycle. The external tombstone is recovery intent; it is not a provider erasure receipt. Provider references remain provider_pending or retention_exception until the provider contract supplies verifiable terminal evidence (#68 / VoxPipe #312).

Legal-hold creation and release must also be recorded in the same independent event stream. A restore must not silently lose a hold created after its backup point.

### 3. Restore reconciliation command

The existing ghif-tombstones CLI provides read-only planning and receipt-chain verification. The remaining operator-only apply command must accept an authenticated tombstone stream, the exact approved plan hash and a restored database/object-store target.

The command has two explicit modes:

- plan: verify the signature, chain continuity, schema versions and sequence checkpoint; resolve opaque identifiers against the restored database; print only aggregate counts and sanitized action categories. It performs no writes.
- apply: repeat all verification, then replay events idempotently using the existing deletion/cleanup services and fenced job transitions. It must not bypass normal retention/legal-hold checks.

A successful apply writes an Ed25519-signed reconciliation receipt to the independent receipt log, using the domain-separated key derived from the identifier HMAC key. It contains the applied-through sequence, resulting event-chain hash, target backup ID and aggregate outcome counts. It does not contain personal data or object keys.

### 4. Replay behavior

- An account tombstone revokes restored sessions and devices, fences processing jobs/outbox work, removes restored OTP/session state, schedules local object cleanup and preserves only minimal non-content recovery metadata.
- A recording tombstone deletes restored transcript/result revisions, fences processing, and schedules the recording object and upload-part cleanup through the existing cleanup ledger.
- A schema-v2 hold-created event restores the active retention exception and its evidence hash/actor role before cleanup. A legacy v1 hold without these fields is a manual-recovery conflict and blocks destructive replay.
- A hold-released or expired-hold event makes the affected cleanup eligible only after its release/expiry is verified.
- An event whose target is already absent is an idempotent no-op, not an error. An event whose target cannot be resolved because the keyed identifier is invalid or the event chain is incomplete is a hard failure.

Provider-side erasure is never inferred from local replay. Replayed provider references remain pending for independent provider reconciliation.

## Fail-closed recovery sequence

1. Restore the paired PostgreSQL/object-store snapshot into an isolated environment.
2. Keep API ingress, recording cleanup workers and processing workers stopped.
3. Obtain the external tombstone stream and keys from the operator-controlled independent failure domain.
4. Verify the backup checkpoint, event-chain continuity, signatures, key IDs, schema compatibility and HMAC identifiers.
5. Run plan; require operator review of aggregate counts and hold exceptions.
6. Run apply; replay all events through the latest verified sequence.
7. Verify no deleted account/session/device/recording/result is visible or processable; verify non-held local objects are absent; verify cleanup jobs and provider references have truthful pending/exception states.
8. Persist the signed reconciliation receipt externally.
9. Only then allow the operator to start the API with ingress closed, verify readiness and authenticated behavior, and finally resume ingress. Enable processing only after provider credentials and tenant mapping are independently validated.

The command must refuse completion when the external register is unavailable, signatures fail, a sequence gap exists, the backup checkpoint is ambiguous, a schema version is unsupported, an active hold conflicts with deletion, or object absence cannot be verified. An operator must not be able to override these failures by manually setting account or cleanup states to completed.

## Security and privacy controls

- Keep tombstones content-free and use keyed identifiers to prevent offline UUID correlation.
- Keep signing/HMAC keys out of Git, CI artifacts, database dumps and object-store backups.
- Restrict register append/read operations to the privacy/backup operator role; audit every export, plan, apply and receipt.
- Do not log event payloads, keyed identifiers, signatures or receipt secrets. Log only sequence ranges, event counts and sanitized error codes.
- Require explicit operator approval for destructive apply; dry-run is the default.
- Enforce idempotency, bounded input sizes, bounded replay batches and transactional checkpoints.
- Never treat local cleanup as provider-side deletion, and never let replay override an active legal hold.

## Acceptance and test matrix

- Restore a snapshot taken before account deletion; replay must make the account and all its sessions/devices unusable and remove non-held local data.
- Restore a snapshot taken before recording deletion; replay must remove transcript/result data and make the audio object unavailable.
- Repeating the same event stream produces no duplicate jobs, objects or cleanup records.
- Missing register, invalid signature, modified event, broken hash chain, sequence gap, unknown schema and mismatched backup checkpoint all fail closed.
- Partial object deletion is retryable; reconciliation is not complete until absence is verified.
- A schema-v2 hold created after the backup is restored before deletion replay with its exact non-sensitive evidence metadata; held data remains and the account reports a retention exception.
- A legacy v1 active hold without evidence metadata is reported as manual recovery required and never bypassed.
- A later hold-release event permits cleanup to resume without erasing the evidence of the prior hold.
- Provider references remain pending/exception and are never marked erased by local replay.
- Tests use disposable PostgreSQL and MinIO and never use production data or provider credentials.

## Non-goals

- Provider-side deletion receipts or backup expiry (#68 / VoxPipe #312).
- Automatic deletion of historical backups or claims of cryptographic erasure.
- A mandatory paid cloud service or a specific vendor's object-lock product.
- Production RPO/RTO claims without measured recovery drills.
