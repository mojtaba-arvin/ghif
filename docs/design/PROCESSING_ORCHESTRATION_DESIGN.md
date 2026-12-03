# Durable processing and VoxPipe Consumer adapter design (Issue #19)

**Status (2026-12-03):** PR #44 delivered the durable job/outbox scaffold; PR #62 added storage-backed verified media and atomic enqueue during recording finalization; PR #73 added the separately managed, opt-in worker and tenant-scoped OIDC service authentication; PR #70 added the owner/device processing status API. VoxPipe PR #305 merged the versioned tenant-scoped result endpoint. Ghif PR #84 implements result paging, immutable persistence and the result API; exact-head acceptance is pending. No live provider dispatch is claimed without owner-managed service credentials and a verified tenant mapping.

## Product and ownership boundary

Ghif owns recording identity, user/device authorization, the durable processing job, retries, status mapping, retention and user-facing APIs. VoxPipe remains an independently deployable audio-processing engine. The adapter depends only on VoxPipe's documented versioned HTTP Consumer API; it must not import VoxPipe Go packages, database models, internal worker code or deployment assumptions.

- No Ghif account, phone number, OTP, refresh token, subscription, user ID or device ID is sent to VoxPipe.
- Ghif never supplies a VoxPipe tenant ID. The configured service bearer token is validated by VoxPipe and maps to the deployment's tenant/capabilities.
- No audio bytes, transcript text, signed URLs, credentials or private storage keys appear in logs or lifecycle events.
- Remote Vault #2 is optional and is not a prerequisite.
- The worker is optional and is not started by the default application. Disabling processing must leave Ghif recording upload, metadata, retention, validation, media delivery and deletion operational.

## Verified VoxPipe contract source

The adapter is limited to the public HTTP Consumer API documented at VoxPipe commit `7a458bdc3f11c3372a4ab0bbb8af186241110bee`:

- `contracts/openapi/ingestion.v1.yaml` (OpenAPI 3.1, contract revision 1.2.0; stable URL major is `/v1`).
- `contracts/examples/consumer-api.md`.
- `contracts/README.md`.

Only the following documented endpoints are in the initial adapter surface:

| Operation | VoxPipe endpoint | Contract behavior |
|---|---|---|
| Create/retrieve ingestion | `POST /v1/ingestions` | `Idempotency-Key`; 201 new or 200 existing session |
| Upload bytes | `PUT /v1/ingestions/{session_id}/content` | Whole-file `application/octet-stream`; 204 on accepted bytes; no byte-range/chunk resume in this API |
| Finalize/enqueue | `POST /v1/ingestions/{session_id}/finalize` | 202 with session ID, job ID and initial job state |
| Read status | `GET /v1/ingestions/{session_id}` | Session plus optional job status/failure |
| Read complete result | `GET /v1/ingestions/{session_id}/result` | Tenant-scoped immutable transcript revision, bounded segment pages; requires `transcript:result:read` |
| Cancel | `DELETE /v1/ingestions/{session_id}` | 202 accepted |

There is no documented public `GET /v1/jobs/{id}` endpoint. Status polling must use the ingestion session resource. VoxPipe PR #305 adds the public result endpoint above. A completed ingestion still does not imply Ghif success: Ghif must fetch every result page, pin transcript ID/revision, verify provenance and source bytes, then atomically persist the result before marking its own job succeeded.

The create request accepts `expected_size_bytes`, `expected_sha256`, optional `content_type_hint`, and `source.kind`. Ghif sends only `source.kind: file_upload`; it omits `external_reference` and `declared_by` to avoid leaking product identifiers. VoxPipe's `upload_url` is a URI reference. Treat it as untrusted response data: resolve relative URLs against the configured base and reject any absolute URL whose scheme/host/port differ from that configured origin. Disable automatic cross-origin redirects.

## Ghif-owned job model

### Atomic enqueue

A successful #18 finalization transaction already commits the recording's `uploaded` state, object metadata and lifecycle event. Once #18 is merged, #19 should extend that same transaction to insert one Ghif processing job. Do not poll recording events asynchronously and hope to enqueue later; that creates a crash window between upload completion and job creation.

Use a separate transactional outbox alongside the processing job. The current scaffold inserts both atomically from an explicit post-validation enqueue operation; it is deliberately not called from recording finalization until #35 is stable. Enforce uniqueness by `(recording_id, workflow_version)`; the initial workflow version is a Ghif-owned constant. PR #62 implements this boundary: the recording's uploaded transition, accepted media validation and processing job/outbox insertion are committed atomically. A retry of finalization returns the existing job, never creates another.

Suggested job fields:
- opaque UUID, recording ID, workflow version, provider name and Ghif-owned state;
- attempt count, maximum attempts, next attempt time, timeout deadline;
- lease expiry and random lease token (fence stale workers);
- provider session ID and provider job ID;
- per-attempt idempotency key, sanitized stable error code and timestamps.

Do not duplicate audio bytes or store transcript content in the job row. Provider references are metadata only.

### Ghif state machine

```text
queued -> dispatching -> processing -> succeeded
   |           |             |
   |           +-> retryable_failure -> queued (bounded)
   |           +-> terminal_failure
   +-> cancelled
processing -> retryable_failure -> queued (bounded)
processing -> terminal_failure
processing -> cancelled
```

- `queued`: durable job exists; no active worker.
- `dispatching`: worker has a valid lease and is creating/uploading/finalizing the VoxPipe ingestion.
- `processing`: VoxPipe accepted the job; Ghif polls its session status.
- `retryable_failure`: sanitized transient failure; scheduled for bounded retry.
- `terminal_failure`: retry budget exhausted or permanent configuration/contract failure.
- `succeeded`: Ghif has fetched and validated the complete VoxPipe result, re-verified the original media digest, and atomically persisted the immutable result plus outbox completion. VoxPipe's `completed` state alone is never sufficient.
- `cancelled`: Ghif cancellation accepted and provider cancellation reconciled where possible.

Upload remains `recordings.status=uploaded` independently of every processing state. Never return processing success from the upload/finalize recording endpoint.

## Provider-neutral interface

The domain service should depend on a small interface that contains no VoxPipe types:

```go
type ProcessingProvider interface {
    Create(ctx context.Context, request ProviderCreateRequest) (ProviderSession, error)
    Upload(ctx context.Context, session ProviderSession, body io.Reader, size int64) error
    Finalize(ctx context.Context, session ProviderSession) (ProviderJob, error)
    Status(ctx context.Context, session ProviderSession) (ProviderStatus, error)
    Cancel(ctx context.Context, session ProviderSession) error
}
```

Ghif domain request fields should be limited to recording size, SHA-256, allowlisted content-type hint and a source kind. They must not contain a user/device identifier, object key or VoxPipe tenant. The provider session type should carry only opaque session/job references needed to resume a dispatch.

The VoxPipe adapter maps these domain types to the exact documented JSON schemas and HTTP paths. A deterministic fake provider implements the same interface for all unit/worker tests.

## Dispatch and recovery protocol

1. Claim a queued/retryable job with `FOR UPDATE SKIP LOCKED`; set a random lease token and expiry. Every later mutation is conditional on that token. Increment the attempt only when a new attempt is committed.
2. Load the uploaded recording by its Ghif recording ID and stream the private object through the #15 Store.Get interface. Verify metadata still matches the immutable size and SHA recorded by #18.
3. Create a VoxPipe ingestion using the per-attempt idempotency key, expected size/hash, content-type hint and `source.kind=file_upload`. Persist the returned session ID before upload. If the HTTP response is lost, retry the same idempotency key; VoxPipe documents create/retrieve idempotency (201/200).
4. Validate the returned upload URL against the configured VoxPipe origin. Stream the object to the documented whole-file content endpoint with the known size; do not buffer the recording in memory. The VoxPipe Consumer API does not provide byte-range resumability, so a failed upload retries the whole object into the same session.
5. Before retrying a finalize request after a lost response, GET the session. If it is already queued/processing/completed, do not finalize again. If it remains receiving, retry finalize on the same session.
6. Persist the provider job ID and transition the Ghif job to processing. Poll `GET /v1/ingestions/{session_id}` with bounded backoff; do not hold a database transaction or a worker lease during a long sleep.
7. Map only documented session/job states. `completed` maps to Ghif `succeeded`; `failed` maps using the documented failure.retryable flag; `cancelled` maps to cancelled. Unknown states or malformed responses are contract errors, never success.
8. On process restart, expired leases are reclaimable. If a provider session ID is persisted, resume status polling. If create response was lost before persistence, the same idempotency key retrieves the same session. A stale worker's lease token must not update a job claimed by a newer worker.
9. On timeout or cancellation, attempt provider cancellation using the documented session DELETE endpoint, then persist a stable Ghif state. Provider cancellation failure must not delete the Ghif recording.
10. Enforce bounded attempts, exponential backoff with jitter, an overall job timeout and a maximum provider response size. Never retry permanent 401/403 configuration failures indefinitely.

### Error mapping

| Provider/network result | Ghif handling |
|---|---|
| 2xx with valid documented schema | Advance state |
| 408, 429, 5xx, connection reset or timeout | Retryable; honor Retry-After when valid |
| 401/403 | Terminal provider-configuration/authentication failure; do not log token |
| 400 or schema-invalid request | Terminal contract/configuration failure |
| 409 | Reconcile with GET session; do not blindly create a new ingestion |
| 404 for a persisted session | Mark a stable provider-session-missing error; do not silently create a duplicate |
| Malformed JSON, oversized response, unknown state | Contract failure; bounded retry only if classified as transient |
| VoxPipe `failed` | Map documented failure code and retryable flag |
| VoxPipe `expired` | Stable session-expired failure; a new provider attempt requires a new per-attempt idempotency key |

## Configuration and operational boundary

Processing is disabled by default. When enabled, configuration is owner-provided:
- `GHIF_PROCESSING_ENABLED`
- `GHIF_PROCESSING_PROVIDER=voxpipe`
- `GHIF_VOXPIPE_BASE_URL`
- `GHIF_VOXPIPE_API_TOKEN`
- bounded request timeout, worker lease, poll interval, max attempts and overall job timeout.

No credential is committed, generated or guessed. CI uses the fake provider and a local mock HTTP server; it never needs a live VoxPipe deployment or paid model. Readiness must not fail the local recording API merely because the optional processor is disabled or unavailable. Worker health and provider availability are reported separately from API readiness.

Logs and metrics may include Ghif job ID, state, attempt number, provider name, duration, HTTP status class and sanitized error code. They must not include tokens, user/device IDs, source payloads, audio, transcript content, object keys or upload URLs.

## Contract and failure test matrix

### Fake-provider unit tests
- Create idempotency: repeated same key returns the same provider session; new attempt key creates a new session only after a prior session is terminal/expired.
- Upload success, truncated stream, provider read failure and retry of the same session.
- Finalize success, response lost after provider acceptance, duplicate finalize and GET-before-retry reconciliation.
- Status transitions: receiving, queued, processing, completed, failed retryable, failed terminal, cancelled and expired.
- Malformed JSON, unknown states, oversized responses and invalid upload URL.
- 401/403 terminal behavior; 408/429/5xx retry behavior; Retry-After parsing.
- Lease expiry and stale-worker fencing; bounded attempts and timeout.

### Local mock VoxPipe HTTP contract tests
- Assert exact `/v1/ingestions` create request and Idempotency-Key.
- Return 201 then 200 replay; assert same session reference.
- Assert the adapter streams `PUT /v1/ingestions/{id}/content` and handles 204.
- Assert finalize 202 includes session/job IDs.
- Assert status is polled only through `GET /v1/ingestions/{id}`; no invented jobs endpoint.
- Assert cancellation uses `DELETE /v1/ingestions/{id}`.
- Reject cross-origin upload URLs and cross-origin redirects.
- Exercise 400/401/403/404/408/409/429/500/503, timeouts and malformed payloads.

### PostgreSQL integration tests
- Exactly one job per recording/workflow version; finalization retry cannot duplicate.
- Recording uploaded state, processing job and lifecycle/outbox record commit atomically.
- Rollback leaves neither a falsely uploaded recording nor an orphan job.
- Worker crash before provider create, after create response loss, after upload, after finalize response loss and during polling.
- Expired lease reclaimed; stale lease token cannot mutate the new worker's job.
- Max attempts and overall timeout lead to deterministic terminal state.
- User/device A cannot read B's job or result; all queries are owner-scoped.
- Processing disabled: recording upload, metadata, retention and deletion continue to work.
- Upload success never implies processing success.

## Implementation gate

Do not implement #19 until PR #27 merges and the following are re-audited on main:
- exact #18 recording status, object metadata and Store.Get signatures;
- finalization transaction boundary where one processing job can be inserted atomically;
- exact recording lifecycle event sequence and retention/deletion interaction;
- exact config and worker shutdown conventions.

Then create a dedicated issue-scoped branch from main, add processing migrations without editing #18 migrations, and make the smallest required change to the merged finalization transaction. Do not stack a code PR on #27 unless a specific dependency forces it; if stacked, set the base to the dependency branch and document merge order.
