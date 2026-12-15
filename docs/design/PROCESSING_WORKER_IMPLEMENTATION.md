# Processing worker implementation (Issue #19 / #45)

## Current boundary

The worker is a separate, optional process built from the same source revision as the API. PR #73 mounts it as the opt-in Compose `processing` profile; the default API/PostgreSQL/MinIO stack does not start it. Recording finalization atomically creates the processing job and outbox row with the uploaded transition (PR #62). The worker is lease-fenced, bounded-concurrency, restart/retry aware and shuts down gracefully.

`VerifiedMediaSource` is implemented over Ghif's object-store abstraction. It resolves media only from recording/user/device IDs, requires accepted server-side media validation, and streams bytes while checking size and SHA-256. No recording object key, bucket name or storage URL is sent to VoxPipe.

## Durable state

Migration 000023 adds:
- processing_jobs: one logical job per (recording_id, workflow_version), provider/session/job references, stable idempotency key, attempt budget, next-attempt time, lease token/expiry and terminal timestamps.
- processing_outbox: one transactional outbox row per job, pending/leased/dispatched/completed state, availability and independent lease fencing.

Repository.Enqueue locks and checks the finalized recording plus accepted validation row, then inserts job and outbox atomically. It is idempotent for a repeated recording/workflow pair. It is not wired into the finalization transaction.

ClaimNext uses FOR UPDATE SKIP LOCKED to claim outbox work. Each claim receives a new lease token; stale dispatching leases can be reclaimed without minting a new idempotency key. ClaimPollable leases due processing jobs after worker restart. Every mutation is fenced by the current lease token. Retryable failures return the outbox to pending; attempts are bounded by the job's persisted max_attempts. Backoff is exponential and capped by worker configuration, with provider Retry-After honored only up to the configured cap.

## VoxPipe Consumer API

The adapter is pinned to the public VoxPipe Consumer API OpenAPI contract revision **1.5.0**, from immutable VoxPipe source commit `705dd017e75d333b9802a7a4a2f514b5a4ae014e` (`contracts/openapi/ingestion.v1.yaml`, blob `1f9771aeb57448d9064f59f12d77463347625c52`). The canonical independent-consumer example is `contracts/examples/consumer-api.md` at that same source commit. The stable URL major is `/v1`; `info.version=1.5.0` pins the current compatible contract revision, not a runtime negotiation header. Consumers accept additive-compatible v1 changes only; a breaking change requires a new URL major and migration path. Do not invent version headers or a separate workflow-dispatch endpoint.

The least-privilege capabilities used by the adapter are:
- `ingestion:write` for idempotent session creation, content upload, finalization and cancellation.
- `ingestion:read` for tenant-scoped session/job status.
- `transcript:result:read` for immutable tenant-scoped transcript result retrieval.

The GHif local product bootstrap creates an ephemeral bearer token with exactly those scopes, derives a distinct VoxPipe tenant UUID, stores the token only in the mode-`0600` local environment file, and configures VoxPipe with only the token hash and tenant mapping. The token is not printed or committed. Production deployments use the configured OIDC `BearerTokenSource`; local static bearer auth is a development-only path.

The adapter uses only these public operations:
- POST /v1/ingestions with Idempotency-Key, expected byte size/hash, content type hint and source.kind=file_upload.
- PUT /v1/ingestions/{session_id}/content with the actual audio bytes as application/octet-stream.
- POST /v1/ingestions/{session_id}/finalize.
- GET /v1/ingestions/{session_id} for reconciliation/polling.
- DELETE /v1/ingestions/{session_id} for cancellation.
- GET /v1/ingestions/{session_id}/result for immutable, tenant-scoped transcript result retrieval, using the dedicated transcript:result:read capability (VoxPipe PR #305).

The adapter does not invent a jobs endpoint, send a tenant ID, forward a Ghif end-user JWT, or substitute an object key/URL for audio bytes. Upload URLs are treated as untrusted: they must resolve to the configured origin and exact session content path; redirects are never followed. Responses are size-bounded, strict JSON, and validated against known session/job states. Network errors, 408, 429 and 5xx are retryable; other HTTP failures are terminal unless a future explicit policy says otherwise.

## Remaining acceptance and deployment prerequisites

- Ghif PR #84 implements deterministic result paging/revision pinning, source-digest re-verification, immutable result persistence and the authenticated owner/device result API. It remains unaccepted until exact-head policy, Go/race/PostgreSQL/MinIO and container checks pass.
- The standalone GHif worker remains optional by default. The integrated product Compose explicitly enables the GHif worker, VoxPipe ingestion worker, model-init service and independently supervised VoxPipe workflow worker. Production service-to-service auth uses the configured OIDC token source, issuer, audience and verified tenant mapping. The local product profile instead generates a disposable least-privilege bearer token and a separate tenant mapping; it is not a production credential. Ghif never forwards end-user JWTs and never invents tenant IDs.
- Deterministic fake-provider tests remain a separate unit/integration layer and are never labeled real VoxPipe execution. GHif #310 runs a separate local-product E2E against the actual VoxPipe HTTP service, its independent PostgreSQL database, the real local Faster-Whisper model and the Ghif-owned result API. It uses disposable local credentials only; external credentialed-provider acceptance #91 remains separate.
- Provider-side erasure/retention remains outside Ghif's current Consumer API and is tracked by Ghif #68 / VoxPipe #304. Account deletion stays provider_pending until the provider reports verifiable erasure or an explicit retention exception.
- Integrated product acceptance is tracked in GHif #310 and must pass against the exact product Compose head, including real transcript output, restart recovery, idempotency, tenant isolation and deletion invalidation. Do not close #308 based on fake-provider tests or VoxPipe's standalone quickstart alone.

The processing worker remains optional for standalone Ghif operation; the integrated product Compose profile enables the real local VoxPipe path. Upload, validation, playback and local deletion must still work when processing is disabled.


## Product-composition implementation pin — 2026-12-15

- VoxPipe main at `705dd017e75d333b9802a7a4a2f514b5a4ae014e` contains the automatic tenant-scoped speech scheduler, independent workflow worker, model initialization and the Consumer API v1 result lifecycle. The scheduler is internal to VoxPipe: finalizing an eligible `file_upload` automatically creates one idempotent speech workflow. GHif must not call an additional public dispatch operation.
- The local model is public MIT `Systran/faster-whisper-tiny`, immutable revision `d90ca5fe260221311c53c58e660288d3deb8d356`, provisioned into a dedicated persistent model-cache volume. Runtime inference is local-files-only; model initialization is a one-shot service on the download network and the workflow worker has no model-download egress.
- GHif product E2E uses the actual local VoxPipe HTTP service and model. It verifies source bytes/hash, durable GHif outbox/job state, one VoxPipe workflow, repeated upload/finalize idempotency, worker/API restart recovery, a non-empty real transcript projected by GHif, cross-owner denial and deletion invalidation. The exact GHif #310 run remains the final cross-repository gate.
- VoxPipe #461 and #462 are complete through PR #465; #463 is intentionally not planned because automatic internal scheduling preserves the existing Consumer API boundary.
