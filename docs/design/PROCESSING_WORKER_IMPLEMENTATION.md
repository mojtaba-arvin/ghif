# Processing worker scaffold (Issue #19)

## Current boundary

This is an optional, unmounted worker scaffold. The application does not start it automatically, and recording finalization does not call it. The explicit enqueue method is separate and refuses recordings unless they are uploaded, not deleted, and have a recording_media_validations.state='accepted' row from Issue #35.

The implementation is intentionally split from internal/recordings. VerifiedMediaSource is the narrow Ghif-owned seam the future composition root must implement after #35 is merged: it must open a user/device-authorized, integrity-verified media stream and return actual size, SHA-256 and verified MIME. No recording object key, bucket name or storage URL is passed to the provider.

## Durable state

Migration 000023 adds:
- processing_jobs: one logical job per (recording_id, workflow_version), provider/session/job references, stable idempotency key, attempt budget, next-attempt time, lease token/expiry and terminal timestamps.
- processing_outbox: one transactional outbox row per job, pending/leased/dispatched/completed state, availability and independent lease fencing.

Repository.Enqueue locks and checks the finalized recording plus accepted validation row, then inserts job and outbox atomically. It is idempotent for a repeated recording/workflow pair. It is not wired into the finalization transaction.

ClaimNext uses FOR UPDATE SKIP LOCKED to claim outbox work. Each claim receives a new lease token; stale dispatching leases can be reclaimed without minting a new idempotency key. ClaimPollable leases due processing jobs after worker restart. Every mutation is fenced by the current lease token. Retryable failures return the outbox to pending; attempts are bounded by the job's persisted max_attempts. Backoff is exponential and capped by worker configuration, with provider Retry-After honored only up to the configured cap.

## VoxPipe Consumer API

The adapter implements only the public versioned contract from VoxPipe contracts/openapi/ingestion.v1.yaml and contracts/examples/consumer-api.md:
- POST /v1/ingestions with Idempotency-Key, expected byte size/hash, content type hint and source.kind=file_upload.
- PUT /v1/ingestions/{session_id}/content with the actual audio bytes as application/octet-stream.
- POST /v1/ingestions/{session_id}/finalize.
- GET /v1/ingestions/{session_id} for reconciliation/polling.
- DELETE /v1/ingestions/{session_id} for cancellation.

The adapter does not invent a jobs endpoint, send a tenant ID, forward a Ghif end-user JWT, or substitute an object key/URL for audio bytes. Upload URLs are treated as untrusted: they must resolve to the configured origin and exact session content path; redirects are never followed. Responses are size-bounded, strict JSON, and validated against known session/job states. Network errors, 408, 429 and 5xx are retryable; other HTTP failures are terminal unless a future explicit policy says otherwise.

## Not yet operational

- No production credential/tenant mapping is configured. A deployment must provide a VoxPipe service bearer token whose verified principal maps to the correct tenant and has only the required scopes. The worker must not guess tenant IDs or reuse a Ghif user token.
- No VerifiedMediaSource implementation is wired to Ghif storage yet.
- No processing worker is started by cmd/ghif and no processing jobs are auto-enqueued. The existing recording cleanup/retention workers remain separate.
- No transcript/result retrieval or user-facing processing status API is implemented.
- End-to-end dispatch, provider restart recovery and Compose validation remain pending exact CI and post-#35 integration.
- Processing remains optional; upload, validation, playback and deletion must work when it is disabled.
