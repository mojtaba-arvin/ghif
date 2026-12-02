# Issue #19 — durable processing and VoxPipe Consumer adapter design

**Status:** design merged in PR #30. PR #44 adds the durable job/outbox repository, lease-fenced worker scaffold, provider-neutral contract and VoxPipe HTTP Consumer adapter. It remains optional and unmounted; enqueue is an explicit operation requiring #35 accepted validation, not a recording-finalization hook.

## Boundary and ownership

- Ghif owns users, devices, recordings, upload/finalization, retention, authorization, processing-job state, retries, leases, outbox, and user-facing processing status.
- VoxPipe remains an independently deployable processing engine. Ghif consumes only the versioned public Consumer API in `contracts/openapi/ingestion.v1.yaml` (currently OpenAPI 3.1, API version 1.2.0).
- No VoxPipe Go package, database schema, worker implementation, or internal HTTP route may be imported or coupled into Ghif.
- No mobile client is required to know about VoxPipe or its credentials.
- `uploaded` remains a Ghif storage-integrity state. It is never mapped to processing success.

## Verified Consumer API contract

The reviewed public contract exposes:

| Operation | Contract | Semantics |
|---|---|---|
| Create/retrieve ingestion | `POST /v1/ingestions` | Requires `Idempotency-Key`; 201 new or 200 replay; 409 conflicting reuse |
| Upload bytes | `PUT /v1/ingestions/{session_id}/content` | `application/octet-stream`; 204 after receipt/integrity check |
| Finalize | `POST /v1/ingestions/{session_id}/finalize` | 202 with durable `AcceptedJob` |
| Read status | `GET /v1/ingestions/{session_id}` | Session plus optional job state |
| Cancel | `DELETE /v1/ingestions/{session_id}` | 202 accepted |
| Asset metadata | `GET /v1/assets/{asset_id}` | Tenant-scoped metadata; no private storage references |

Authentication is bearer JWT. Required scopes are `ingestion:write` for create/upload/finalize/cancel, `ingestion:read` for status/assets and the dedicated `transcript:result:read` for complete ingestion result retrieval. The result scope does not grant lexical transcript search or indexing. Tenant identity is derived from the verified bearer principal; the request body does not accept a tenant identifier.

Create request requires `expected_size_bytes`, lowercase 64-character `expected_sha256`, and `source.kind`. Optional fields include `content_type_hint` and source metadata. Supported source kinds are `file_upload`, `device_capture`, `telephony`, `live_stream`, and `import`.

The `AcceptedJob` state enum is `pending | leased | completed | dead | cancelled`. The ingestion status state enum is `created | receiving | finalizing | queued | processing | completed | failed | cancelled | expired`. Job status includes attempts, max attempts and optional last error code.

Important contract boundary: VoxPipe's API receives media bytes through the content endpoint. It does not accept a Ghif object key or a MinIO URL as a substitute for bytes. The adapter must stream the finalized Ghif object through the public content endpoint, with exact size and SHA-256 from Ghif's verified metadata.

## Unresolved deployment prerequisite: tenant-scoped credentials

The Consumer API derives tenant identity from the bearer principal. Ghif and VoxPipe are independently deployed; this design does not assume their JWT issuers, signing keys, or tenant IDs are shared.

Before implementation, deployment configuration must define how Ghif obtains a VoxPipe credential whose verified principal maps to exactly one Ghif tenant and has only `ingestion:write` / `ingestion:read` / `transcript:result:read` scopes. Do not forward a Ghif end-user access token unless the deployments explicitly establish compatible issuer, audience, tenant and scope semantics. Do not put credentials in the database, logs, fake fixtures, or user-facing APIs.

## Ghif-owned durable job lifecycle

Proposed Ghif states: `queued`, `running`, `retryable_failure`, `terminal_failure`, `succeeded`, `cancelled`.

- After #18 merges, inspect its exact finalized recording state, object metadata and streaming APIs before defining foreign keys or service signatures.
- In one PostgreSQL transaction, persist the processing job and outbox event against the finalized recording. A uniqueness constraint on the Ghif recording/revision prevents duplicate logical jobs.
- A dispatcher claims outbox work with a lease token and expiry. It must not hold a DB transaction open during network or object-store streaming.
- The worker first creates/retrieves the VoxPipe ingestion with a stable persisted `Idempotency-Key`, then streams the verified recording bytes, then calls finalize.
- A timeout after create/finalize is an unknown outcome, not proof of failure. Reconcile with `GET /v1/ingestions/{session_id}`; replay creation with the same idempotency key. Never mint a new key just because a response was lost.
- Persist VoxPipe session/job identifiers only after validating their format and response shape. They are provider references, not Ghif public IDs.
- Worker lease expiry allows a later worker to reconcile and continue. Lease tokens fence stale workers from committing results.
- Retry only transient network failures, 408/429, and retryable 5xx according to bounded exponential backoff and Retry-After. Treat validation/auth/permission/conflict responses as non-retryable until configuration or data is corrected.
- A provider 202 means the provider durably accepted work; it does not mean processing succeeded. Poll status with bounded cadence until a terminal state or operational deadline.
- Map provider `completed` to Ghif `succeeded` only after validating the required status fields. Map `dead` / `failed` to terminal failure with a safe error code. Provider cancellation remains distinct from upload cancellation.
- Cancellation and deletion semantics must be explicitly reconciled after #18 review; do not assume deleting an uploaded recording cancels or deletes a provider-side job.

## Provider-neutral adapter contract (design sketch, not implementation)

The Ghif domain should depend on semantic operations rather than VoxPipe paths or wire structs:

- Create or retrieve an ingestion from an idempotency key, expected size/hash, content hint and source kind.
- Stream content for a previously created ingestion.
- Finalize an ingestion and receive a provider job reference.
- Read ingestion/job status.
- Request cancellation where the Ghif lifecycle permits it.

The HTTP implementation translates those operations into the exact versioned Consumer API above. The fake implementation exposes the same semantic contract and deterministic controls for accepted/replayed create, upload integrity, pending/completed/failed status, timeout-before-response, malformed response, 4xx/5xx, rate limit, and cancellation.

The fake must not pretend to test VoxPipe internals. A local HTTP contract fixture should assert method, path, headers, scopes, JSON fields, status codes, streaming content length/hash, and response schemas against the checked-in OpenAPI contract.

## Failure and idempotency matrix

| Failure | Required behavior |
|---|---|
| Create response lost | Retry same idempotency key; retrieve same session |
| Create 409 | Mark conflict/configuration error; do not create a new logical Ghif job |
| Content timeout | Reconcile provider status; retry content only according to provider session state and contract |
| Finalize response lost | GET ingestion status before any replay |
| Provider 429/5xx | Bounded retry, respect Retry-After, retain Ghif job |
| Provider 4xx auth/validation | Terminal/configuration failure; no blind retries |
| Malformed JSON/schema | Treat as provider protocol failure; do not mark success |
| Worker restart / stale lease | New worker claims and reconciles by stored provider references/idempotency key |
| Duplicate dispatch | One Ghif job and one provider ingestion via stable idempotency key |
| Provider completed | Mark Ghif processing succeeded; upload state remains uploaded |
| Provider dead/failed | Mark Ghif processing terminal failure; retain recording per Ghif retention policy |

## Required tests after #18 merges

- Fake-provider unit tests for success, duplicate create, duplicate dispatch, 4xx, 5xx, 408/429, timeout before/after provider acceptance, malformed JSON/schema, cancellation and status transitions.
- HTTP contract tests against a local VoxPipe-compatible server derived from the versioned OpenAPI document.
- PostgreSQL tests for transactional outbox creation, unique job per recording/revision, lease fencing, bounded retry, stale-job recovery and worker restart.
- Streaming tests proving exact byte count and SHA-256 without buffering the full recording.
- Race tests for concurrent finalization/outbox insertion, duplicate dispatch, lease expiry and cancellation.
- Authorization tests ensuring a user cannot read another user's processing job or result.
- Assert in every relevant test that upload completion is not processing completion.

## Explicit non-goals

No VoxPipe internal imports, no model execution in CI, no paid AI calls, no mobile implementation, no dashboard, no Kubernetes, no microservices, no Remote Vault v1 publication, and no production cloud deployment requirement.
