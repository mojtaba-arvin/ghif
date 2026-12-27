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

- `local_cleanup_pending`: sessions/devices are revoked, local processing jobs are cancelled, and non-exempt GHif object deletion plus VoxPipe local erasure are being retried through their durable ledgers. The phone identity is retained only until non-exempt local cleanup and local provider erasure finish.
- `retention_exception`: non-exempt local cleanup is complete, but one or more recordings are under an active operator-managed legal/regulatory hold. The phone number is nulled; held recordings remain explicitly counted and are not reported as deleted. Expired or released holds resume the cleanup ledger.
- `provider_pending`: GHif media cleanup and VoxPipe local active-data erasure are complete and no active local retention exception remains, but one or more external-provider or historical-backup references remain unresolved. The phone number is nulled and the account remains unable to authenticate. This is not end-to-end deletion completion.
- `completed`: local cleanup is complete, no active local retention exception remains and there are no pending provider references.

The status response reports aggregate counts: local recordings remaining, pending storage cleanup, provider erasure references and active retention exceptions. A provider reference may temporarily be keyed by the GHif processing-job ID while a create request is in flight or its response was lost; the job retains the stable idempotency key needed to reconcile that unknown outcome. Local erasure work is tracked separately in `recording_provider_erasure_jobs`; it does not turn an external-provider or backup retention exception into a successful deletion. The status response does not expose phone numbers, recording IDs, object keys, provider tokens, legal case references or raw transcript/audio content.

## Independent tombstone register (opt-in)

For deployments that need deletion intent to survive a restore of an older PostgreSQL/object-store pair, configure the independent signed register:

```sh
GHIF_TOMBSTONE_REGISTER_PATH=/var/lib/ghif-independent/tombstones.jsonl
GHIF_TOMBSTONE_SIGNING_PRIVATE_KEY=<base64 Ed25519 seed (32 bytes) or private key (64 bytes)>
GHIF_TOMBSTONE_IDENTIFIER_HMAC_KEY=<base64 secret with at least 32 random bytes>
```

All three settings are required together. Keep both keys in the deployment secret manager. The register directory must be operator-owned, private, durable, outside the database/object-store backup failure domain, and on a filesystem with working POSIX advisory locks and `fsync` semantics. Do not place it inside the paired backup directory or the media bucket.

When configured, account deletion, direct recording deletion and scheduled retention append a signed, hash-linked event and sync it to disk before changing the corresponding database state. Account and recording references are HMAC-derived opaque values; the register does not contain raw IDs, phone numbers, object keys, media, transcripts, raw external case references or receipt secrets. Schema-v2 hold events retain only the validated SHA-256 reference hash and finite operator role so a restore can reconstruct the evidence row without exposing the case reference. The opaque hold reference is persisted in `recording_retention_exceptions.register_hold_ref` and remains stable if restore generates a new local row UUID. Existing v1 events remain verifiable; a legacy active hold without these fields requires manual recovery. Repeating the same intent is idempotent. If the register cannot be opened, verified or synced, the database transaction is rolled back and the destructive operation fails closed.

A tombstone can remain in the independent register if a later database transaction fails. This is intentional: it preserves the user's deletion intent across a subsequent restore; retrying the same request reuses the same event. Protect and back up the register and signing/HMAC keys independently.

The restore-time reconciliation implementation is shipped and disposable-CI verified: the isolated snapshot exporter, deterministic plan, explicit apply, signed receipt, restore verification and API/worker startup fences are implemented. The six-event/nine-action drill passed, including partial-failure retry, repeated replay, tenant isolation and active/released/expired holds ([run #48817501877](https://github.com/mojtaba-arvin/ghif/actions/runs/48817501877)). Follow [RESTORE_RECONCILIATION.md](RESTORE_RECONCILIATION.md) for the mandatory procedure. For every restored deployment, configure the restore gate in both API and worker and keep ingress/workers stopped until replay and receipt verification succeed. This CI evidence does not establish production RPO/RTO, off-host durability or provider-side erasure.

## Provider boundary

VoxPipe Consumer API v1.5.0 provides tenant-scoped local erasure through `POST /v1/ingestions/{session_id}/erasure` and `GET /v1/erasures/{erasure_id}`, requiring `ingestion:erase`. GHif now records each local deletion in `recording_provider_erasure_jobs` and processes it through a lease-fenced worker with stable erasure idempotency. If an ingestion create outcome was ambiguous, the worker replays the original ingestion idempotency key to recover the session ID; it never re-uploads the deleted audio. Individual recording state remains `deletion_pending` until GHif verifies object absence and VoxPipe reports `local_state=completed`. Account deletion uses the same local erasure ledger while keeping `account_deletion_provider_refs` as a separate aggregate for provider/backup evidence. VoxPipe local completion proves only that active local media and derived rows are absent; `provider_state`, `provider_retention`, `backup_retention` and `legal_hold` remain distinct. Provider-side deletion receipts, backup expiry and retention exceptions remain tracked by VoxPipe #312 and coordinated through GHif #68. Do not treat cancellation or a local cleanup receipt as provider/backup erasure.

## Data categories and retention

- Upload sessions expire after 24 hours by default (`GHIF_RECORDING_SESSION_TTL`).
- Uploaded audio and its object-store parts use a 90-day default retention window (`GHIF_RECORDING_RETENTION`); the self-hosting operator may configure a different positive duration. An explicit user deletion request schedules asynchronous cleanup immediately.
- Transcript result revisions are local derived data. Ghif deletes them on recording deletion, scheduled retention and account deletion. Result-access audit rows contain no transcript text or audio.
- OTP challenges and refresh/access sessions are removed/revoked in the deletion transaction. Device rows are revoked and anonymized to preserve referential integrity.
- The phone number is nulled after non-exempt local cleanup. Minimal recording, cleanup, processing-job and provider-reference tombstones remain for recovery and idempotency; unresolved provider references have no automatic TTL and must not be purged before reconciliation.
- Historical database/object-store backups are controlled by the operator's backup retention policy. Deleting live data does not retroactively rewrite an existing backup, and restoring an older pair can reintroduce data unless the independent signed deletion register is replayed. GHif implements the isolated plan/apply replay, signed receipt verification and fail-closed API/worker startup gate; its disposable drill passed in [run #48817501877](https://github.com/mojtaba-arvin/ghif/actions/runs/48817501877). This is implementation/CI evidence, not proof of production RPO/RTO, off-host backup expiry or provider-side erasure. Never claim cryptographic erasure from a live cleanup receipt alone.

## Operator-managed legal holds

Use the shipped `/ghif-tombstones` operator command; do not write directly to `recording_retention_exceptions` with SQL. The command appends the independent signed register event first, then commits the database mutation. It requires the API container's database URL and all three register settings:

```sh
GHIF_TOMBSTONE_REGISTER_DIR=/srv/ghif-independent
GHIF_TOMBSTONE_REGISTER_PATH=/var/lib/ghif-independent/tombstones.jsonl
GHIF_TOMBSTONE_SIGNING_PRIVATE_KEY=<base64 Ed25519 seed or private key>
GHIF_TOMBSTONE_IDENTIFIER_HMAC_KEY=<base64 secret with at least 32 random bytes>
GHIF_TOMBSTONE_PUBLIC_KEY=<base64 Ed25519 public key>
```

The default Compose file stores the register in a dedicated named volume, separate from PostgreSQL and MinIO data volumes; this is suitable for local development but shares the host failure domain. For production, set `GHIF_TOMBSTONE_REGISTER_DIR` to an absolute path on a separate durable disk and use `compose.tombstone-volume.yaml` to mount it at `/var/lib/ghif-independent`. The container runs as UID/GID 65532, so a bind-mounted directory must be writable by that identity. Keep the private signing and HMAC keys in the deployment secret manager (or a mode-0600 local environment file), never in the register directory or source control. The public key is safe to retain separately for verification.

For a dedicated production register disk, create and permission the directory before starting Compose, then use the optional volume override. The default named volume remains suitable for local development.

```sh
mkdir -p "$GHIF_TOMBSTONE_REGISTER_DIR"
# On Linux, grant the container identity write access:
sudo chown 65532:65532 "$GHIF_TOMBSTONE_REGISTER_DIR"
docker compose -f compose.yaml -f compose.tombstone-volume.yaml up -d --build api
```

After configuring the secrets, start/recreate the API image so it contains the operator binary and receives the environment:

```sh
docker compose up -d --build api
docker compose exec -T api /ghif-tombstones public-key
```

The public-key command prints the base64 Ed25519 public key derived from the configured private key. Store that value as `GHIF_TOMBSTONE_PUBLIC_KEY` and recreate the API service before using `verify`.

Create a hold only for an existing uploaded recording, before account deletion or cleanup has started. The command validates ownership/state, reason code, operator role, reference hash and optional future expiry; the database trigger remains the final guard.

```sh
RECORDING_ID="<recording-uuid>"
HOLD_ID="$(uuidgen | tr '[:upper:]' '[:lower:]')"
CASE_REFERENCE="<external-case-reference>"
REFERENCE_HASH="$(printf '%s' "$CASE_REFERENCE" | shasum -a 256 | awk '{print $1}')"

docker compose exec -T api /ghif-tombstones hold-create \
  --recording-id "$RECORDING_ID" \
  --hold-id "$HOLD_ID" \
  --reason-code legal_hold \
  --reference-hash "$REFERENCE_HASH" \
  --created-by privacy-operator
```

Allowed create reasons are `legal_hold`, `regulatory_retention` and `investigation`. Allowed operator roles are `privacy-operator`, `security-operator`, `compliance-operator` and `system-operator`. To set a finite expiry, add `--expires-at '2027-01-01T00:00:00Z'` (RFC3339 with an explicit timezone). Do not pass the raw external reference, case documents or personal information to Ghif; only its lowercase SHA-256 digest is stored.

Release a hold exactly once with an explicit reason:

```sh
docker compose exec -T api /ghif-tombstones hold-release \
  --hold-id "$HOLD_ID" \
  --released-by privacy-operator \
  --release-reason-code hold_lifted
```

Allowed release reasons are `hold_lifted`, `expiry_confirmed`, `superseded` and `other`. Repeating the identical create/release command is idempotent. Reusing an ID with different details or attempting a conflicting second release is rejected.

Verify the external register independently:

```sh
docker compose exec -T api /ghif-tombstones verify
```

The command emits only aggregate event counts and the latest verified sequence. It never prints canonical account, recording or hold IDs.

**Crash and failure semantics:** the signed event is appended and fsynced before the database transaction commits. If the register is unavailable or invalid, the database mutation is not committed. If the database commit fails after the external append, the register intentionally retains the deletion/hold intent; retry the exact same command with the same IDs and values. Do not edit or remove the signed event. The database row and external event are therefore recoverable across the append/commit crash window, but the register is not a distributed transaction.

This operator lifecycle is distinct from restore-time tombstone replay. The signed register and hold create/release integration do not by themselves reconcile an older backup. Use the shipped plan/apply workflow and verify that the signed receipt covers the current register head and selected backup ID. Both API and worker startup gates must be enabled and pass before restored ingress or processing is exposed; see [RESTORE_RECONCILIATION.md](RESTORE_RECONCILIATION.md). The disposable drill verifies the implementation only; production recovery and off-host durability still require operator evidence.

## Operator recovery

The existing recording cleanup worker retries storage deletion with a fenced lease and verifies object absence before marking a recording deleted. Inspect `recording_cleanup_jobs.last_error_code` and object-store connectivity when local cleanup remains pending. Do not manually mark jobs succeeded or force the account state to completed. Local VoxPipe erasure is reconciled by the GHif erasure worker and the recording finalization reconciler. Provider-pending accounts remain blocked until the separate external-provider and backup evidence tracked by GHif #68 is reconciled.

No audio, transcript, OTP, access token, refresh token or phone number is copied into the deletion ledger.
