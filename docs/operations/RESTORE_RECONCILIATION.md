# Restore reconciliation operator runbook

Status: **draft / fail-closed**. Read-only planning, the append-only signed receipt ledger and receipt-chain verification are implemented. The #116 core coordinator and current-head receipt verifier are implemented, and both API and processing-worker startup paths now enforce the opt-in receipt gate. The concrete PostgreSQL/MinIO apply target and operator apply command remain outstanding. This is not permission to expose a restored instance.

Parent: Ghif #88. Delivery is split across #111 (signed hold lifecycle), #115 (read-only plan), #116 (explicit apply and signed receipt), #117 (disposable restore harness) and this runbook (#118).

## Non-negotiable recovery boundary

A PostgreSQL dump and MinIO bucket mirror are one paired point-in-time backup. The independent deletion register and its signing/HMAC keys are a separate recovery source. Restoring an older pair without replay can resurrect an account, recording, transcript/result or processing reference deleted after the backup checkpoint.

**Until #115 and #116 are merged and the #117 restore-from-before-deletion drill passes, keep the restored API, ingress and all workers stopped.** Verifying the register signature alone is not reconciliation.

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

The register verifier checks signature, hash-chain integrity, schema and sequence continuity. The #116 core coordinator revalidates the signed register, checkpoint and complete plan before invoking an idempotent target interface, and `VerifyRestoreReceipt` checks that the latest signed receipt covers the current register head. The runtime startup gate is wired into both the API and processing-worker processes; the concrete database/object-store target is still not available.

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

A schema-v2 hold created after the backup must be reconstructed with its validated reference hash, operator role and stable `register_hold_ref` before any deletion replay. The apply phase may generate a new local row UUID, but must preserve the exact opaque register reference so later release events still join the original event stream. A currently active hold blocks destructive replay. A release event records the releasing operator role and does not erase the earlier hold event. Legacy v1 hold events remain verifiable, but if an active v1 hold lacks reconstruction metadata the planner must return `manual_recovery_required`; no replacement hash or actor may be fabricated.

## Plan, review, apply and receipt

The deterministic planner and `ghif-tombstones plan` CLI are available for a supplied content-free snapshot. The signed receipt ledger and `ghif-tombstones verify-receipts` are also available. The #116 core apply coordinator now enforces exact plan-hash confirmation, per-action verification, idempotent retry after partial failure, per-event outcomes and receipt append only after successful verification. `VerifyRestoreReceipt` rejects a receipt that does not cover the current register head. The repository still lacks an automated PostgreSQL/MinIO snapshot exporter, concrete apply target and operator apply command; the startup gate is wired but cannot pass until a valid receipt has been produced. A hand-written or incomplete snapshot is not recovery evidence. Do not start the restored service until the full workflow and restore drill pass.

1. **Plan (#115, partial):** the CLI verifies the independent signed register and exact backup checkpoint, then produces a deterministic plan and sanitized conflict list from a supplied JSON snapshot. The snapshot must contain only opaque HMAC references and aggregate state; never put canonical IDs, audio, transcript content or credentials in it. The snapshot's `backup_id`, `register_sequence` and `register_hash` must match the selected paired backup checkpoint.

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

Run the shipped binary inside an isolated container with the register and snapshot mounted read-only:
```sh
GHIF_TOMBSTONE_REGISTER_PATH=/recovery/tombstones.jsonl \
GHIF_TOMBSTONE_PUBLIC_KEY="$TOMBSTONE_PUBLIC_KEY" \
/ghif-tombstones plan \
  --snapshot-file /recovery/restore-snapshot.json \
  --backup-id backup-2026-12-05T120000Z \
  --checkpoint-sequence 12 \
  --checkpoint-event-hash "$BACKUP_CHECKPOINT_EVENT_HASH" \
  --evaluated-at 2026-12-06T07:00:00Z
```

Use a fixed RFC3339 `--evaluated-at` value when comparing/repeating a plan; changing it can legitimately change expiry/hold outcomes and the plan hash. The command is read-only and requires only the public verification key.
2. **Operator review:** confirm the exact plan hash, event sequence range, aggregate counts and hold exceptions. Approval must bind to that plan hash.
3. **Apply (#116):** the core coordinator revalidates the exact approved plan and invokes an idempotent target, preserving active holds and refusing manual-recovery conflicts. The concrete PostgreSQL/MinIO target must use the existing cleanup/retention services and independently verify object absence before receipt append.
4. **Receipt:** the signed append-only receipt ledger and chain verifier are implemented. The coordinator emits one outcome per replay event and appends only after all target actions are verified. The startup helper additionally checks backup ID, checkpoint hash and current register head; API/worker startup verification is wired and remains mandatory in restored deployments.
5. **Restore drill (#117):** restore a backup taken before deletion, replay the later tombstones, repeat the replay, inject partial failure and prove that deleted content cannot reappear while held content remains protected.

Only after all five steps pass may the operator proceed to readiness checks and controlled ingress restoration. Enable processing workers last, after provider credentials and tenant mapping are separately validated.

## Failure handling

- Missing or invalid register/key: stop; do not expose the restore.
- Sequence gap, unknown schema/event, invalid signature or backup checkpoint mismatch: stop; do not skip events.
- Active legal hold: preserve the held data and report a retention exception.
- Partial object deletion or database failure: keep the instance fenced and resume only from the same verified plan.
- Provider erasure pending: preserve the truthful pending/exception state. Local replay is not a provider erasure receipt (#68).
- Missing evidence or unmeasured recovery duration: do not claim RPO/RTO or cryptographic erasure.

## Key custody and backup separation

- Keep the signing private key and HMAC key in the deployment secret manager; never put them in Git, the backup archive, the object bucket, issue comments or CI artifacts.
- Keep the verification public key and key IDs in a separate recovery location. Retain the ability to verify every event still in the register across key rotation.
- Store the register outside the PostgreSQL and MinIO backup failure domain. For a production deployment, use a separately backed-up durable disk or object-lock-capable external store only after the operator has selected and tested it; no paid vendor is assumed.
- Restrict read/append/export access to privacy and backup operators. Record operator actions without logging event payloads or opaque identifiers.
- Keep the register append-only. Never truncate it, rewrite an earlier event or move an immutable tag/receipt to hide a failure.

## Evidence record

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
