# Recording ingestion state machine and contract-test plan (Issue #18)

**Status:** design only. #18 requires the merged #15 persistence/storage foundation and #17 identity/device authorization. This document does not add migrations, HTTP handlers, storage calls or code against unmerged interfaces.

## Ownership and persistence boundary

- Ghif owns recording identity, upload sessions, authorization, idempotency, lifecycle, retention and deletion.
- PostgreSQL is authoritative for recording/session state, ownership, idempotency keys, part receipts, object metadata and cleanup work.
- Object storage holds audio bytes and temporary upload parts. Object keys are opaque server-generated values; never derive paths from user input.
- VoxPipe does not own upload sessions, user/device identity, recordings or Ghif metadata.
- Mobile clients use a separately reviewed public contract. This internal proposal is not the Remote Vault v1 specification.

## State model

### Recording

`created → uploading → finalizing → uploaded → deletion_pending → deleted`

Additional terminal/recovery states:
- `failed`: unrecoverable validation or integrity failure; no uploaded object is exposed.
- `expired`: session expired before successful finalization; cleanup is scheduled.
- `deletion_pending`: deletion is accepted but not complete; object cleanup remains retryable.
- `deleted`: metadata tombstone retained according to retention policy; object absence has been confirmed.

**Invariant:** `uploaded` means the complete byte stream is durably stored and its observed size and SHA-256 have been verified, with corresponding PostgreSQL metadata committed. It does not mean processing or transcription has completed.

### Upload session

`open → finalizing → completed`

Alternative terminal/recovery states:
- `cancelled`: user cancellation accepted; temporary parts are scheduled for cleanup.
- `expired`: expiry reached before completion.
- `failed`: validation/integrity failure; no recording is reported uploaded.
- `finalizing` carries a bounded lease/attempt marker so another worker can recover after a crash.

Each transition is conditional and persisted. Reject transitions not explicitly allowed; never infer state from object existence alone.

## Proposed API operations (not yet a published client contract)

- Create an authenticated recording/upload session with an idempotency key and declared media metadata.
- Upload a numbered bounded part/chunk with content length and checksum.
- Inspect session status and accepted part receipts.
- Finalize with expected total size and SHA-256.
- Cancel an incomplete session.
- Read recording metadata and upload state under user/device authorization.
- Request deletion and inspect cleanup state.

Do not expose internal object keys, MinIO credentials, bucket names or service endpoints.

## Bounded resumability proposal

The current #15 object-store abstraction intentionally provides simple Put/Get/Head/Delete only. #18 must re-audit the merged interface before selecting a resumable mechanism; do not assume a multipart API exists.

A candidate compatible design is:
1. Persist the session and limits in PostgreSQL before accepting bytes.
2. Store each bounded part as a separate temporary object under a server-generated session namespace. Record part number, observed size, checksum and object key in PostgreSQL.
3. Enforce maximum part size, total bytes, part count, concurrent writes, session lifetime and per-user/device quotas before storage writes.
4. Duplicate part number with the same checksum/size is idempotent; conflicting bytes for an accepted part are rejected.
5. Finalization claims the session under a row lock/lease, verifies contiguous part numbering and expected total size, then streams parts in order into a final object using bounded buffers (e.g. `io.Pipe`); do not assemble the entire recording in memory.
6. Compute SHA-256 over the exact concatenated stream. Verify the resulting object using Head/metadata and compare observed size/hash before marking the recording uploaded.
7. Commit the final recording state and object metadata transactionally in PostgreSQL. Temporary parts are deleted only after durable finalization; cleanup failures remain retryable.
8. If the process crashes after object write but before metadata commit, a reconciliation task identifies unreferenced staging/final objects and safely resumes or removes them after a grace period.

An alternative S3 multipart implementation is acceptable only if the final provider-neutral contract supports the required create/upload/list/complete/abort semantics and MinIO integration tests prove it. Do not leak MinIO-specific types into recording domain code.

## Idempotency and concurrency

- Scope idempotency keys to authenticated user/device and operation; store a request fingerprint and stable result.
- Same key + same request returns the same session/recording result. Same key + different request returns a conflict.
- Use unique constraints as the final guard; application read-then-write checks alone are insufficient.
- Part receipt writes are unique by (session_id, part_number); concurrent duplicate requests must converge to one accepted checksum.
- Finalization uses a conditional state transition/row lock and a stable operation ID. Concurrent finalizers must not create multiple visible recordings or overwrite a committed object.
- A retry after a lost response returns the committed state, not a second upload.
- Cancellation/expiry racing with finalization must resolve under a single PostgreSQL transaction/lock order.

## Ownership and authorization

- Derive user ID from a validated authenticated session, never from request JSON/path parameters.
- Every create/status/part/finalize/cancel/read/delete operation checks user ownership and device ownership.
- User A must not distinguish User B's recording/session from a nonexistent ID via response body, status or timing.
- A revoked device/session cannot continue an in-flight operation beyond the explicitly documented authorization boundary.
- Never expose internal storage keys or permit user-controlled path traversal.

## Integrity, media and resource limits

- Enforce both declared and observed size; reject chunked requests that exceed the configured total.
- Allowlist media/container types and inspect actual bytes rather than trusting Content-Type alone.
- Duration validation must be bounded and use a trusted parser; do not shell out to arbitrary user-controlled commands.
- Compute SHA-256 while streaming and verify the completed stored object before finalization.
- Reject missing, duplicated, reordered or truncated parts; never publish partial bytes as uploaded.
- Apply request, idle, total-session and storage-operation timeouts; cap concurrent uploads per user/device and globally.
- Do not log request bodies, audio bytes, full phone numbers, access/refresh tokens or object credentials.

## Deletion and retention

- Deletion request first commits `deletion_pending` and an auditable cleanup record; it does not claim that bytes are already gone.
- Object deletion is retryable and idempotent. Only transition to `deleted` after object absence is confirmed.
- A failed object delete remains pending with bounded backoff and observable attempts.
- Expired/cancelled sessions schedule temporary-part cleanup.
- Retention policy is explicit and server-enforced; client settings cannot weaken system/legal limits.
- Keep a tombstone/metadata record long enough to make retries and audit deterministic, without retaining unnecessary personal data.

## Contract and security test matrix

| Area | Positive case | Negative / recovery cases |
|---|---|---|
| Session creation | Authenticated owner creates session once | Missing/revoked auth, wrong device, invalid limits, idempotency-key conflict |
| Upload bounds | Valid part within configured size | Oversized body, too many parts, total-size overflow, concurrent quota exhaustion |
| Resume | Accepted parts survive process restart | Missing part, duplicate part, conflicting duplicate checksum, expired session |
| Integrity | Correct concatenated SHA-256 finalizes | Truncated stream, incorrect expected hash/size, corrupt stored object |
| Media validation | Supported declared and observed media accepted | Spoofed MIME, unsupported container, malformed header, duration/size policy violation |
| Finalization | One finalization returns stable uploaded result | Concurrent finalizers, retry after lost response, crash between object write and DB commit |
| Storage failures | Put/Get/Head/Delete succeed | MinIO unavailable, timeout, partial write, missing object, permission error |
| Metadata consistency | PostgreSQL references verified final object | DB rollback after object write, object missing for committed row, unreferenced object reconciliation |
| Authorization | Owner can inspect and manage recording | Cross-user/device read, upload, finalize, cancel or delete; revoked session |
| Deletion | Cleanup confirms object absence then tombstones | Delete timeout, repeated delete, process crash, DB failure during cleanup |
| Retention | Eligible objects enter cleanup | User attempts to extend beyond system limit; retention worker retries |
| Privacy | Responses contain stable state and opaque IDs | Object keys, credentials, audio, tokens or personal data leak in logs/errors |

Run deterministic fake-storage failure-injection tests for all DB/storage failure windows. Run integration tests against disposable PostgreSQL and MinIO for durable behavior, restart recovery, object metadata and deletion. No paid services or VoxPipe execution are needed.

## Safe implementation sequence

1. Merge #15 and re-audit the exact storage interface, metadata repository and migration runner on main.
2. Merge #17 and re-audit authentication/session/device ownership APIs.
3. Decide and document the provider-neutral resumable storage contract; extend the object-store abstraction only in #18.
4. Add recording/session migrations after both dependencies are stable.
5. Implement domain state transitions and repository transaction tests before HTTP handlers.
6. Add upload endpoints with streaming limits and idempotency.
7. Add integrity verification, recovery and deletion workers.
8. Run PostgreSQL/MinIO integration tests and cross-user/device negative tests.

## Explicit non-goals

No transcript generation, processing jobs, VoxPipe adapter, model execution, Android/iOS code, dashboard, Remote Vault publication, microservices, Kubernetes or license change.


## Exact #15 storage-interface audit (merged main)

Audited against main merge commit `fcc39b93edd1cb4ee6f1d58f44c46b705a8ae9b9`; this section replaces any assumption that #18 may rely on a multipart/list API.

The provider-neutral `objectstore.Store` contract currently exposes exactly:

- `Put(ctx, key, reader, size, contentType, metadata) -> ObjectInfo`
- `Get(ctx, key) -> io.ReadCloser`
- `Head(ctx, key) -> ObjectInfo`
- `Delete(ctx, key) -> error`

`ObjectInfo` contains key, size, content type, ETag and user metadata. `Put` requires a known non-negative size and non-empty content type. The interface does **not** expose List, multipart create/upload/complete/abort, conditional writes, server-side compose, versioning or checksum verification. #18 must not pretend those capabilities exist or import MinIO types into the domain.

The MinIO adapter:
- Validates object keys before Put/Get/Head/Delete and rejects absolute, non-clean and traversal-like keys.
- Uses known-size `PutObject`, returns size/ETag/metadata, uses `StatObject` for Head, and verifies object existence with Stat before returning a Get stream.
- Deletes with `RemoveObject`; #18 must test missing-object deletion behavior and make cleanup idempotent.
- Creates the configured bucket if absent and exposes a bucket Check for readiness.

The PostgreSQL metadata repository currently exposes:
- `RecordObject`: upsert object key, size, content type, SHA-256 hex, ETag.
- `GetObjectRecord`: read those fields and created_at by object key.
- `DeleteObjectRecord`: delete metadata by object key.

These database operations are not atomic with object-store operations. #18 therefore must persist an intent/staging row and server-generated object key before each object write, then record observed size/hash/ETag and transition state only after Head verification. Cleanup/recovery must be driven from PostgreSQL's known staging/final object keys; the current Store has no List operation with which to discover arbitrary orphan objects. Use unique, never-reused object keys so the current metadata upsert cannot overwrite another recording's object metadata.

## #18 implementation constraints derived from the audit

1. Use a staging-object-per-part strategy for bounded resumability. Each part has a known size and checksum before calling Store.Put; PostgreSQL stores the opaque key and accepted receipt.
2. Finalization streams accepted parts in order through a bounded pipe into Store.Put. The expected total size is known from the upload session, so it satisfies the existing Put contract. Compute SHA-256 on the exact stream; then call Store.Head and compare observed size plus persisted checksum metadata before committing `uploaded`.
3. Persist the final object key and a `finalizing` lease/operation ID before the final Put. If the process crashes after Put but before the final DB commit, a retry can Head the same key and either verify/commit or delete it after the recovery grace period.
4. Since Store lacks List and multipart abort, cleanup workers must enumerate PostgreSQL staging-part/final-object rows, not bucket contents. A future List capability requires a separate interface review and conformance tests.
5. The existing `storage_objects` table is a generic object metadata ledger, not the recording state machine. #18 needs its own recording/upload-session/part receipt schema after #17 merges; do not overload `storage_objects` with upload lifecycle state.
6. Keep the finalization transaction short: no long streaming I/O while holding a PostgreSQL row lock. Claim with a bounded lease, stream outside the transaction, then conditionally commit by lease/operation ID. Recovery handles stale leases.
7. Test the exact four-method Store contract against MinIO and a deterministic failure-injection fake: Put size mismatch, Get missing object, Head metadata mismatch, Delete retry/missing object, timeout, and process interruption at every DB/object boundary.

No #18 migrations, handlers, storage calls or code have been added by this documentation update. The implementation remains gated on #17 merging and a fresh audit of its exact auth/session/device APIs.
