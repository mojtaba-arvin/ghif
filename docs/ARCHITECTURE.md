# Ghif architecture

**Status:** current implementation boundary, 2026-12-03. This document distinguishes merged `main` behavior from the pending changes in PR #84. It is not a production certification.

## Product and ownership boundaries

Ghif is a self-hostable Go modular monolith and product control plane. It owns:

- User identity, sessions, device registration and authorization.
- Recording metadata, upload sessions, integrity verification and object lifecycle.
- Processing-job orchestration, provider credentials/configuration and user-visible processing state.
- Persisted result revisions, provenance, access audit, retention and account-deletion orchestration.

VoxPipe is an independently deployable audio-processing engine. It owns audio processing and provider-specific processing state. Ghif calls only VoxPipe's documented, versioned Consumer API using a service identity and least-privilege scopes. Ghif does not import VoxPipe internal packages or database models, and never forwards end-user JWTs to VoxPipe.

The provisional Remote Vault document is a client-contract proposal, not a dependency of the Ghif backend and not a stable or published API.

## Deployment model

- One API process and one separately runnable processing worker, built from the same Go repository.
- PostgreSQL is the source of truth for identity, devices, recordings, jobs, processing metadata, results, audit and deletion state.
- MinIO is the local Compose object-store default. An S3-compatible endpoint can be configured; no mandatory cloud service is required.
- The default Compose profile starts the API and local dependencies. The opt-in `processing` profile adds the worker. Processing remains disabled unless an operator supplies explicit provider URL, OIDC issuer/audience, service credentials and tenant UUID mapping.
- API and worker images run as non-root. Production Compose requires immutable image digests. Multi-architecture publication, SBOM and provenance are implemented in the merged container release workflow.

Ghif is not split into microservices. Kubernetes, a mandatory hosted control plane, paid AI execution and dashboard expansion are non-goals.

## Implemented module boundaries

The current repository is organized around these logical modules:

- `identity`: OTP/session lifecycle, refresh-token rotation, authentication and account deletion.
- `recordings`: recording ownership, upload/finalization lifecycle, media validation and retention.
- `processing`: durable jobs/outbox, worker leases/retries, VoxPipe Consumer API adapter, result persistence and result authorization.
- `storage`: object-store interface and MinIO/S3-compatible implementation.
- `database`: PostgreSQL pool, migrations and transaction boundaries.
- `httpapi` and `config`: HTTP contracts, middleware, readiness and explicit runtime configuration.

These are in-process module boundaries, not independently deployed services. There is no shipped dashboard module or dashboard UI in this delivery scope.

## Recording and processing lifecycle

1. An authenticated owner/device creates an upload session. The API validates media constraints and server-side integrity; client-provided filenames, MIME types and hashes are not trusted without validation.
2. Finalization commits the verified object and recording metadata, then creates the durable processing job/outbox work. Upload completion is distinct from processing completion.
3. The worker claims a job with a lease, uses the stable idempotency key and service identity to call VoxPipe, and persists the provider session reference. Retries and lease recovery must not create duplicate logical work.
4. Provider status is not Ghif success. A job becomes successful only after Ghif has fetched and validated the complete result and durably persisted it.

### Result retrieval status

The versioned VoxPipe Consumer API for tenant-scoped transcript retrieval is merged in VoxPipe PR #305.

Ghif's complete result integration is in PR #84 and is not yet merged. It adds bounded pagination, immutable revision pinning, canonical hash verification, provenance persistence and an owner/device-scoped result endpoint. On the current branch, the result and job/outbox success transition are committed atomically. Until PR #84 passes exact-head checks and merges, do not describe the result API as released on `main`.

## Security and tenant isolation

- User-facing recording, job and result reads are authorized against the authenticated user and device ownership.
- Worker-to-VoxPipe authentication uses an OIDC service principal with explicit issuer, audience, tenant UUID mapping and the minimum required scopes.
- Tenant identity is derived from verified service credentials, never from a caller-supplied tenant ID.
- End-user JWTs, provider tokens, OTPs, phone numbers, signed object URLs, audio and transcript content are not written to ordinary logs.
- A missing provider mapping or credential is a startup/configuration failure; the worker must not guess a tenant or silently fall back to another identity.

## Privacy and deletion

Merged `main` includes receipt-based account deletion, immediate session/device revocation and asynchronous local cleanup. A local deletion receipt is not evidence that VoxPipe or historical backups have erased their copies. Accounts with unresolved provider references remain `provider_pending`.

PR #84 adds operator-managed recording legal holds, explicit `retention_exception` state, held-result preservation and provider-reference fencing. These changes remain pending until the PR passes exact-head checks and merges. A hold is recorded through operator database access; there is no public legal-hold API or dashboard.

VoxPipe provider-side erasure and retention receipts remain an external dependency tracked by Ghif #68, VoxPipe #304 and VoxPipe #312. Never report end-to-end deletion while those receipts are absent.

The paired PostgreSQL/MinIO restore drill in Ghif #49 passes its CI fixture. Restoring a backup taken before a deletion can still resurrect older data: independent deletion-tombstone replay is not automated. See [the backup/restore runbook](operations/BACKUP_RESTORE.md) and [account-deletion runbook](operations/ACCOUNT_DELETION.md).

## Remote Vault contract status

[`docs/contracts/REMOTE_VAULT_V1_DRAFT.md`](contracts/REMOTE_VAULT_V1_DRAFT.md) is explicitly **NOT STABLE / NOT IMPLEMENTED**. It is an internal design aid only. There is no separately versioned public contract repository, conformance guarantee or published stable v1. Do not claim Android/iOS v1 compatibility.

## Operational evidence and limitations

- The API/worker images, non-root runtime and multi-architecture publication are merged. The publication workflow generates SBOM and provenance and publishes immutable digests.
- The paired backup/restore drill is CI fixture evidence, not a production RPO/RTO guarantee.
- PR #84 adds API/worker readiness checks, Compose profile validation and worker fail-closed tests; these remain pending exact-head CI.
- No live provider credentials, SMS delivery, provider erasure, production deployment or production traffic have been verified by this repository state.
