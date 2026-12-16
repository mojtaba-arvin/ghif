# Restore reconciliation operator runbook

Status: **implementation and disposable drill verified; operator procedure remains fail-closed**. PR #184 merged the concrete PostgreSQL/MinIO snapshot exporter and apply target, scoped cleanup, v2 hold reconstruction/release, fail-closed legacy handling and snapshot/apply/verify-restore CLI at `f73f8688706656ede5a94e6789f84f18698b9208`. PR #188 merged the full #117 backup/restore drill and this runbook at `37ea60a5e292788b465624f344883dfe7e71b0dd`. The six-event/nine-action drill, partial-failure retry, repeated replay, tenant isolation, active/released/expired holds, signed receipt, Go/race, Compose, multi-architecture images, documentation and policy checks all passed in current-main workflow run [#48817501877](https://github.com/mojtaba-arvin/ghif/actions/runs/48817501877) on head `038efd47895cae2186401c5f696ebbae06756e11`. Both API and processing-worker startup paths enforce the opt-in receipt gate. This is not permission to expose a restored instance or a production RPO/RTO claim.

Parent: Ghif #88. Delivery is split across #111 (signed hold lifecycle), #115 (read-only plan), #116 (explicit apply and signed receipt), #117 (disposable restore harness) and this runbook (#118).

## Non-negotiable recovery boundary

A PostgreSQL dump and MinIO bucket mirror are one paired point-in-time backup. The independent deletion register and its signing/HMAC keys are a separate recovery source. Restoring an older pair without replay can resurrect an account, recording, transcript/result or processing reference deleted after the backup checkpoint.

**For every real recovery, keep the restored API, ingress and all workers stopped until the independent register has been replayed against the selected paired backup, the signed receipt covers the current register head, and the operator has completed readiness checks.** Verifying the register signature alone is not reconciliation.

## Before restore

1. Select one verified backup ID. Confirm the PostgreSQL dump and object-store mirror were captured from the same quiesced window.
2. Obtain the independent register, Ed25519 verification key, HMAC key and key IDs from the operator-controlled secret/recovery system. Do not recover the register from the same database/object-store backup being restored.
3. Verify the register file and key provenance before copying them into the isolated restore environment. Preserve the original source read-only.
4. Provision a separate restore project, PostgreSQL database and MinIO bucket. Never use production endpoints or buckets for the drill.
5. Keep ingress, API and worker processing disabled. The processing Compose profile must remain opt-in.

## Restore the paired backup

Follow [BACKUP_RESTORE.md](BACKUP_RESTORE.md) for the exact database/object-store restore steps and checksum verification. Preserve object metadata required by Ghif's SHA-256 verification. Record the backup ID, database snapshot timestamp, object-store checkpoint, application commit and schema migration version in the operator's recovery record.

Do not expose a partially restored database or bucket. Missing objects, hash mismatches, unsupported migrations or ambiguous snapshot pairing are hard stops.

## Verify the independent register

The register verifier checks signature, hash-chain integrity, schema and sequence continuity. The #116 coordinator revalidates the signed register, checkpoint and complete plan before invoking the concrete idempotent PostgreSQL/MinIO target. The snapshot exporter uses a repeatable read-only PostgreSQL transaction and object HEAD checks; it does not create a missing bucket. Apply is scoped to the planned recording and cannot drain unrelated tenant cleanup jobs. VerifyRestoreReceipt checks that the latest signed receipt covers the current register head. The runtime startup gate remains mandatory in both API and processing-worker processes.

For a source checkout, the current verifier is:

```sh
GHIF_TOMBSTONE_REGISTER_PATH=/secure/recovery/tombstones.jsonl \
GHIF_TOMBSTONE_PUBLIC_KEY="$TOMBSTONE_PUBLIC_KEY" \
go run ./cmd/ghif-tombstones verify
```

The operator CLI is included in the API image by merged PR #114. Use the shipped image command rather than installing Go or packages on the operator workstation:

```sh
docker compose exec -T api /ghif-tombstones verify
```

The verifier reports aggregate event counts and sequence only. It must not print canonical account, recording or hold IDs, media, transcripts or credentials.

## Enforce the restore startup gate

Every restored deployment must enable the startup gate independently in **both** the API container and the processing-worker container. Configure these non-secret values in each process environment:

```sh
GHIF_RESTORE_RECONCILIATION_REQUIRED=true
GHIF_RESTORE_TOMBSTONE_REGISTER_PATH=/recovery/tombstones.jsonl
GHIF_TOMBSTONE_RECEIPT_PATH=/recovery/receipts.jsonl
GHIF_TOMBSTONE_PUBLIC_KEY=BASE64_ED25519_PUBLIC_KEY
GHIF_RESTORE_IDENTIFIER_HMAC_KEY=BASE64_IDENTIFIER_HMAC_KEY
GHIF_RESTORE_BACKUP_ID=the-exact-restored-backup-id
```

The public key is the base64-encoded Ed25519 register-verification key; it is not the signing private key. The restore-specific identifier HMAC key is a base64-encoded secret of at least 32 bytes and is used to derive a domain-separated Ed25519 receipt-signing key in memory. The original tombstone register private key is never needed in the restore CLI, API or worker. The restore-specific register path is read-only configuration; the processing worker receives only the verification public key and identifier HMAC key, not the register signing private key. The API may separately receive writer configuration for normal account/recording deletion.

With the gate enabled, the API verifies the signed register and latest receipt before database migrations, object-store initialization, listener creation or its managed workers. The processing worker verifies before opening its health listener or starting job polling. Missing files, invalid signatures/chains, a receipt that does not cover the current register head, or a backup-ID mismatch stop that process. Do not set the flag to false to work around a failed restore; keep the restored environment isolated and repair/re-run reconciliation.

The restore CLI uses the identifier HMAC key to sign the receipt with a derived key; API and worker derive the matching public key for verification. The register public key remains dedicated to verifying the external tombstone register and is never reused as the receipt signer.

The setting is intentionally opt-in for ordinary non-restored installations. It is mandatory for every restored deployment and must be applied to both independently launched processes; setting it only on the API does not fence a separately deployed worker.

## Hold lifecycle

The signed event format supports hold-created and hold-released events. The operator create/release service and shipped command are merged in #111 / PR #114. Do not use manual SQL to create or release a hold; use the commands in [ACCOUNT_DELETION.md](ACCOUNT_DELETION.md).

A schema-v2 hold created after the backup must be reconstructed with its validated reference hash, operator role and stable `register_hold_ref` before any deletion replay. The apply phase may generate a new local row UUID, but must preserve the exact opaque register reference so later release events still join the original event stream. A currently active hold blocks destructive replay and the local VoxPipe erasure worker. A release event records the releasing operator role and does not erase the earlier hold event. Legacy v1 hold events remain verifiable, but if an active v1 hold lacks reconstruction metadata the planner must return `manual_recovery_required`; no replacement hash or actor may be fabricated.

## Plan, review, apply and receipt

The deterministic planner, live PostgreSQL/MinIO snapshot exporter, concrete apply target and snapshot, plan, apply, verify-restore and verify-receipts CLI commands are available. The #116 apply coordinator enforces exact plan-hash confirmation, a matching GHIF_RESTORE_BACKUP_ID, the restore startup fence, independent source-register path, per-action verification, scoped cleanup, idempotent retry after partial failure, per-event outcomes and receipt append only after successful verification. A missing object bucket fails closed; the apply command never creates an empty replacement bucket. VerifyRestoreReceipt rejects a receipt that does not cover the current register head. The #117 drill exercises six signed events and nine planned actions against a restored PostgreSQL/MinIO pair. It injects a partial failure after recording cleanup, proves no receipt is written on failure, retries the same plan, repeats replay, verifies tenant isolation, preserves active-hold media in `deletion_pending`, and cleans released/expired hold media while retaining their evidence. A hand-written or incomplete snapshot is not recovery evidence. The drill is disposable CI evidence, not production RPO/RTO proof.

1. **Snapshot and plan (#115/#116):** run snapshot against the restored PostgreSQL database and existing MinIO bucket. It reads a repeatable read-only database view, checks object presence and emits only opaque HMAC references and aggregate state. The independent register path and GHIF_RESTORE_BACKUP_ID are mandatory; the snapshot's backup_id, register_sequence and register_hash bind to the selected paired backup checkpoint. Review the generated file, then run plan with a fixed RFC3339 evaluation time. Do not substitute a hand-written or incomplete snapshot.

Example snapshot shape (all references are opaque 64-character HMAC values):
```json
{
  "backup_id": "backup-2026-12-05T120000Z",
  "register_sequence": 12,
  "register_hash": "64-character-event-hash",
  "accounts": [{"ref": "64-character-account-reference"}],
  "recordings": [{
    "ref": "64-character-recording-reference",
    "account_ref": "64-character-account-reference",
    "object_present": true,
    "result_rows": 2,
    "provider_references": 1,
    "holds": []
  }]
}
```

`provider_references` is the aggregate count of unresolved local VoxPipe erasure jobs and external account provider/backup references; it is not proof of external provider deletion.

Capture the live snapshot inside the isolated restore environment. Set GHIF_RESTORE_BACKUP_ID to the exact paired backup ID, mount the independent register read-only, and provide only the verification public key and identifier HMAC key:
```sh
GHIF_RESTORE_BACKUP_ID=backup-2026-12-05T120000Z \
GHIF_RESTORE_TOMBSTONE_REGISTER_PATH=/recovery/tombstones.jsonl \
GHIF_TOMBSTONE_PUBLIC_KEY="$TOMBSTONE_PUBLIC_KEY" \
GHIF_RESTORE_IDENTIFIER_HMAC_KEY="$RESTORE_IDENTIFIER_HMAC_KEY" \
GHIF_DATABASE_URL="$RESTORED_DATABASE_URL" \
GHIF_S3_ENDPOINT="$RESTORED_S3_ENDPOINT" \
GHIF_S3_ACCESS_KEY="$RESTORED_S3_ACCESS_KEY" \
GHIF_S3_SECRET_KEY="$RESTORED_S3_SECRET_KEY" \
GHIF_S3_BUCKET="$RESTORED_S3_BUCKET" \
/ghif-tombstones snapshot \
  --backup-id backup-2026-12-05T120000Z \
  --checkpoint-sequence 12 > /recovery/restore-snapshot.json
```

Run the shipped binary inside the same isolated container with the source register and snapshot mounted read-only:
```sh
GHIF_RESTORE_TOMBSTONE_REGISTER_PATH=/recovery/tombstones.jsonl \
GHIF_TOMBSTONE_PUBLIC_KEY="$TOMBSTONE_PUBLIC_KEY" \
/ghif-tombstones plan \
  --snapshot-file /recovery/restore-snapshot.json \
  --backup-id backup-2026-12-05T120000Z \
  --checkpoint-sequence 12 \
  --checkpoint-event-hash "$BACKUP_CHECKPOINT_EVENT_HASH" \
  --evaluated-at 2026-12-06T07:00:00Z > /recovery/restore-plan.json
```

Use a fixed RFC3339 `--evaluated-at` value when comparing/repeating a plan; changing it can legitimately change expiry/hold outcomes and the plan hash. The command is read-only and requires only the public verification key.
2. **Operator review:** confirm the exact plan hash, event sequence range, aggregate counts and hold exceptions. Approval must bind to that plan hash.
3. **Apply (#116):** after the operator has reviewed and approved the exact plan_hash, keep the API, ingress and workers stopped and keep the restore gate enabled. The apply command requires GHIF_RESTORE_RECONCILIATION_REQUIRED=true, the exact backup ID, an absolute independent register path, a separate absolute receipt path, the HMAC key, PostgreSQL and the existing MinIO bucket. It uses existing identity/recording cleanup and retention semantics, preserves active holds, refuses legacy holds without reconstructable evidence, verifies object absence and appends the receipt only after all actions pass. Recording cleanup enqueues the durable local VoxPipe erasure dependency; the normal GHif worker processes it only after the restore fence is released. Apply never calls external-provider or backup-deletion APIs directly.
Apply only after review. The plan hash is the explicit approval binding; the restore fence must remain enabled in both API and worker environments:
```sh
GHIF_RESTORE_RECONCILIATION_REQUIRED=true \
GHIF_RESTORE_BACKUP_ID=backup-2026-12-05T120000Z \
GHIF_RESTORE_TOMBSTONE_REGISTER_PATH=/recovery/tombstones.jsonl \
GHIF_RESTORE_IDENTIFIER_HMAC_KEY="$RESTORE_IDENTIFIER_HMAC_KEY" \
GHIF_TOMBSTONE_PUBLIC_KEY="$TOMBSTONE_PUBLIC_KEY" \
GHIF_TOMBSTONE_RECEIPT_PATH=/recovery/receipts.jsonl \
GHIF_DATABASE_URL="$RESTORED_DATABASE_URL" \
GHIF_S3_ENDPOINT="$RESTORED_S3_ENDPOINT" \
GHIF_S3_ACCESS_KEY="$RESTORED_S3_ACCESS_KEY" \
GHIF_S3_SECRET_KEY="$RESTORED_S3_SECRET_KEY" \
GHIF_S3_BUCKET="$RESTORED_S3_BUCKET" \
/ghif-tombstones apply \
  --plan-file /recovery/restore-plan.json \
  --confirm-plan-hash "$APPROVED_PLAN_HASH"
```

The apply command requires the source register and receipt paths to be distinct absolute paths. It refuses to create a missing bucket, migrate the restored database or weaken the startup gate. If an object deletion or database step fails, no receipt is written; keep the instance fenced and retry the same plan after the scoped cleanup job is eligible again. Do not replace the plan or alter the checkpoint to bypass a partial failure.

Before starting the API or workers, verify that the signed receipt covers the current independent register head:
```sh
GHIF_RESTORE_BACKUP_ID=backup-2026-12-05T120000Z \
GHIF_RESTORE_TOMBSTONE_REGISTER_PATH=/recovery/tombstones.jsonl \
GHIF_TOMBSTONE_RECEIPT_PATH=/recovery/receipts.jsonl \
GHIF_TOMBSTONE_PUBLIC_KEY="$TOMBSTONE_PUBLIC_KEY" \
GHIF_RESTORE_IDENTIFIER_HMAC_KEY="$RESTORE_IDENTIFIER_HMAC_KEY" \
/ghif-tombstones verify-restore
```

`verify-receipts` verifies the receipt ledger chain; `verify-restore` additionally checks the exact backup ID, current register head, checkpoint hash, source-key fingerprint and fully applied event range. The API and worker startup gate independently repeat this coverage check. Keep the gate enabled until both processes start successfully.

4. **Receipt:** the signed append-only receipt ledger and chain verifier are implemented. The coordinator emits one outcome per replay event and appends only after all target actions are verified. The startup helper additionally checks backup ID, checkpoint hash and current register head; API/worker startup verification is wired and remains mandatory in restored deployments.
5. **Restore drill (#117):** restore a backup taken before deletion, replay the later tombstones against the real PostgreSQL/MinIO target, repeat the replay, inject partial failure and retry the same plan, prove unrelated tenant isolation, preserve active-held media, and verify released/expired hold cleanup. The drill must verify the signed receipt against the independent register head.

Only after all five steps pass may the operator proceed to readiness checks and controlled ingress restoration. Enable processing workers last, after provider credentials, tenant mapping and the operator-managed production `ingestion:erase` OIDC scope are separately validated. If that scope is absent, local erasure remains pending/failed and recordings are not marked deleted.

## Failure handling

- Missing or invalid register/key: stop; do not expose the restore.
- Sequence gap, unknown schema/event, invalid signature or backup checkpoint mismatch: stop; do not skip events.
- Active legal hold: preserve the held data and report a retention exception.
- Partial object deletion or database failure: keep the instance fenced and resume only from the same verified plan.
- Local VoxPipe erasure pending: keep the recording in deletion_pending until the tenant-scoped erasure worker verifies local_state=completed. A completed local receipt does not prove external-provider deletion or backup expiry.
- External provider/backup erasure pending: preserve the truthful provider_pending/retention_exception state. Local VoxPipe erasure is not an external provider or backup erasure receipt (#68).
- Missing evidence or unmeasured recovery duration: do not claim RPO/RTO or cryptographic erasure.

## Key custody and backup separation

- Keep the signing private key and HMAC key in the deployment secret manager; never put them in Git, the backup archive, the object bucket, issue comments or CI artifacts.
- Keep the verification public key and key IDs in a separate recovery location. Retain the ability to verify every event still in the register across key rotation.
- Store the register outside the PostgreSQL and MinIO backup failure domain. For a production deployment, use a separately backed-up durable disk or object-lock-capable external store only after the operator has selected and tested it; no paid vendor is assumed.
- Restrict read/append/export access to privacy and backup operators. Record operator actions without logging event payloads or opaque identifiers.
- Keep the register append-only. Never truncate it, rewrite an earlier event or move an immutable tag/receipt to hide a failure.

## Evidence record

The 2026-12-11 disposable drill is recorded in [PR #188](https://github.com/mojtaba-arvin/ghif/pull/188) and [workflow run #48817501877](https://github.com/mojtaba-arvin/ghif/actions/runs/48817501877). Its synthetic CI timings and fixtures must not be used as production RPO/RTO or provider-erasure evidence.

For each drill, record only:
- exact Ghif commit and workflow run;
- backup ID and source checkpoint;
- verified register sequence range and chain hash;
- plan hash and operator approval reference;
- aggregate applied/already-applied/blocked counts;
- restore and replay durations measured by the drill;
- signed receipt verification result.

Do not upload production backups, secrets, audio, transcript content or canonical identifiers as CI artifacts.

Related: #88, #111, #115, #116, #117, #118, #68, [backup/restore runbook](BACKUP_RESTORE.md), [account-deletion runbook](ACCOUNT_DELETION.md), [tombstone register](TOMBSTONE_REGISTER.md).
