# Processing worker implementation (Issue #19 / #45)

## Current boundary

The worker is a separate, optional process built from the same source revision as the API. PR #73 mounts it as the opt-in Compose `processing` profile; the default API/PostgreSQL/MinIO stack does not start it. Recording finalization atomically creates the processing job and outbox row with the uploaded transition (PR #62). The worker is lease-fenced, bounded-concurrency, restart/retry aware and shuts down gracefully.

`VerifiedMediaSource` is implemented over Ghif's object-store abstraction. It resolves media only from recording/user/device IDs, requires accepted server-side media validation, and streams bytes while checking size and SHA-256. No recording object key, bucket name or storage URL is sent to VoxPipe.

## Durable state

Migration 000023 adds:
- processing_jobs: one logical job per (recording_id, workflow_version), provider/session/job references, stable idempotency key, attempt budget, next-attempt time, lease token/expiry and terminal timestamps.
- processing_outbox: one transactional outbox row per job, pending/leased/dispatched/completed state, availability and independent lease fencing.

Migration 000035 adds recording_provider_erasure_jobs: a durable, lease-fenced local-erasure outbox keyed to the original processing job. If the original ingestion create outcome was ambiguous, the erasure worker replays the original ingestion idempotency key to recover the provider session before requesting erasure. Erasure requests use their own stable idempotency key; expired leases and process restarts never create a second logical deletion.

Repository.Enqueue locks and checks the finalized recording plus accepted validation row, then inserts job and outbox atomically. It is idempotent for a repeated recording/workflow pair. It is not wired into the finalization transaction.

ClaimNext uses FOR UPDATE SKIP LOCKED to claim outbox work. Each claim receives a new lease token; stale dispatching leases can be reclaimed without minting a new idempotency key. ClaimPollable leases due processing jobs after worker restart. Every mutation is fenced by the current lease token. Retryable failures return the outbox to pending; attempts are bounded by the job's persisted max_attempts. Backoff is exponential and capped by worker configuration, with provider Retry-After honored only up to the configured cap.

## VoxPipe Consumer API

The adapter implements only the public versioned contract from VoxPipe contracts/openapi/ingestion.v1.yaml and contracts/examples/consumer-api.md:
- POST /v1/ingestions with Idempotency-Key, expected byte size/hash, content type hint and source.kind=file_upload.
- PUT /v1/ingestions/{session_id}/content with the actual audio bytes as application/octet-stream.
- POST /v1/ingestions/{session_id}/finalize.
- GET /v1/ingestions/{session_id} for reconciliation/polling.
- DELETE /v1/ingestions/{session_id} for cancellation.
- GET /v1/ingestions/{session_id}/result for immutable, tenant-scoped transcript result retrieval, using the dedicated transcript:result:read capability (VoxPipe PR #305).
- POST /v1/ingestions/{session_id}/erasure with a stable Idempotency-Key and GET /v1/erasures/{erasure_id} for tenant-scoped local erasure (VoxPipe Consumer API v1.5.0; requires ingestion:erase). DELETE /v1/ingestions/{session_id} remains cancellation only and is not treated as data erasure.

The adapter does not invent a jobs endpoint, send a tenant ID, forward a Ghif end-user JWT, or substitute an object key/URL for audio bytes. Upload URLs are treated as untrusted: they must resolve to the configured origin and exact session content path; redirects are never followed. Responses are size-bounded, strict JSON, and validated against known session/job states. Network errors, 408, 429 and 5xx are retryable; other HTTP failures are terminal unless a future explicit policy says otherwise.

## Remaining acceptance and deployment prerequisites

- Ghif PR #84 implements deterministic result paging/revision pinning, source-digest re-verification, immutable result persistence and the authenticated owner/device result API. It remains unaccepted until exact-head policy, Go/race/PostgreSQL/MinIO and container checks pass.
- The worker remains disabled by default. Enabling it requires operator-managed VoxPipe OIDC token URL/client credentials, issuer, audience and a tenant mapping that VoxPipe verifies. Ghif never forwards end-user JWTs and never invents tenant IDs.
- CI uses deterministic fake providers; no real VoxPipe credentials, production tenant mapping, live transcription or paid model execution are claimed.
- GHif #346 coordinates recording deletion across two independent local owners: GHif verifies original media/object cleanup, and the erasure worker waits for VoxPipe local_state=completed. Only then can an individual recording leave deletion_pending. A VoxPipe local receipt does not prove external-provider deletion or backup expiry; provider_state, provider_retention, backup_retention and legal_hold remain separate evidence and are not represented as deleted.
- The disposable local product bootstrap grants ingestion:erase only to its short-lived, tenant-scoped local service token. Production OIDC scope changes remain operator-managed through GHIF_VOXPIPE_OIDC_SCOPE; the scope is optional at startup, but missing permission causes erasure to fail closed and the recording remains deletion_pending. Account-deletion provider/backup acceptance remains tracked independently by GHif #68.
- Worker-profile runtime acceptance and full Compose restart/retry/cancellation smoke evidence remain required before declaring the processing path operational.

Processing remains optional; upload, validation, playback and local deletion must work when it is disabled.
