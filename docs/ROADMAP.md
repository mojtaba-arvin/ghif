# Ghif roadmap (2026-12)

**Status:** the Go HTTP foundation is merged (PR #14, commit `8f7809b8d3eb6ffeade6c2f32a45917b6f91cb53`) and local PostgreSQL/migrations/MinIO infrastructure is merged (PR #24, merge commit `fcc39b93edd1cb4ee6f1d58f44c46b705a8ae9b9`). Identity/device implementation is in progress on `feat/issue-17-identity-device`; recording and processing remain gated on stable identity and ingestion interfaces. This roadmap distinguishes merged evidence from planned work.

## Product goal

Ghif is the product backend/control plane for a user-facing recording product. It owns identity, devices, recording metadata and lifecycle, remote ingestion/storage, processing orchestration, product APIs and dashboard-facing views.

Mobile clients must not depend on Ghif's internal routes, Go packages, database schema or deployment details. They integrate through the independently versioned Remote Vault Contract. VoxPipe remains an independent speech-intelligence engine called through a provider-neutral adapter.

## G0 — Repository and architecture foundation

- Confirm the project license before substantive public contributions. Current LICENSE is MIT; a previous plan considered Apache-2.0. No license change is made by this roadmap.
- [x] Establish Go toolchain/version, module layout, formatting, static analysis, unit-test and CI policy. The initial Go module, HTTP entry point, configuration, JSON logging, health/readiness endpoints, graceful shutdown, tests and PR CI job were merged in #13 / PR #14. The API is a runnable foundation, not yet a database-backed product.
- Define a modular-monolith architecture and ADRs; avoid premature microservices.
- [x] Add reproducible Docker Compose for local PostgreSQL and MinIO; no paid cloud dependency. Merged in #15 / PR #24.
- [x] Define configuration, local-only secret examples, structured logs, health/readiness and versioned migrations. Merged in #15 / PR #24.
- Define data classification, consent, retention, deletion, audit and tenant isolation.
- Publish OpenAPI only after the Remote Vault contract boundary is agreed.

**Exit:** a clean checkout starts the local stack and runs deterministic tests without paid services or secrets.

## G1 — Identity and devices (implementation in progress)

- [ ] Implement E.164 phone identity and OTP challenge/verify lifecycle (current branch adds the implementation and migrations 000003–000011).
- [ ] Add provider-neutral OTP delivery, test-only fake and opt-in owner-configured Kavenegar adapter.
- [ ] Store only keyed OTP verifiers; enforce expiry, attempt limits, resend cooldown and phone/IP/device rate limits.
- [ ] Add EdDSA access-token validation, opaque refresh-token rotation/reuse detection and session/device registry.
- [ ] Add device registration, ownership and revocation; audit-event persistence remains deferred.
- Explicit account deletion and privacy/data-retention policy.

**Exit:** authenticated users can register/revoke devices with tests for replay, brute force, expiry and authorization boundaries.

## G2 — Recording metadata and ingestion

- Recording lifecycle state machine and metadata contract.
- Streaming upload session with resumable chunks, bounded sizes and timeouts.
- MIME/content validation, duration/media validation, SHA-256 integrity and idempotency.
- MinIO/S3-compatible storage adapter; local Compose MinIO is the reference development target.
- Persist upload and recording state in PostgreSQL; never acknowledge durable completion before metadata/object commit is verified.
- Retention, deletion, retry and orphan reconciliation.

**Exit:** a recording can be uploaded/resumed, verified, retrieved under authorization and deleted with auditable lifecycle transitions.

## G3 — Durable processing and VoxPipe adapter

- Durable job/outbox pattern with bounded retries, lease/recovery and dead-letter state.
- Provider-neutral VoxPipe adapter with versioned request/response and provenance.
- Snapshot model/provider/config versions per job.
- Store transcript/structured outputs as derived artifacts linked to source recording and processing revision.
- Do not require paid model/provider execution in ordinary CI.

**Exit:** a recording can be submitted to a configured local/self-hosted VoxPipe endpoint, retried safely and reconciled without duplicate processing.

## G4 — Product API and dashboard

- User-owned devices and recording list/detail.
- Upload and processing status, transcript/insights availability.
- Search, pagination and filters with tenant authorization.
- Retention, deletion, export and account controls.
- Auditable user-visible errors and operational diagnostics.

**Exit:** the product can manage the full recording lifecycle through documented APIs with integration tests.

## G5 — Security, reliability and release

- Threat model review, authorization/tenant isolation tests, abuse/rate-limit tests.
- Backup/restore drill and documented RPO/RTO only when measured.
- Object-store lifecycle and deletion verification.
- Observability, alerting, cost controls and incident/runbook.
- Self-hosted release with versioned migrations, configuration docs and upgrade/rollback guide.
- Multi-tenant operational hardening only when there is a concrete deployment need; keep tenant boundaries in data model from G0.

## Cross-project integration sequence

1. Publish the Remote Vault Contract as a standalone, versioned specification repository (#2).
2. Add JSON fixtures, OpenAPI and mock server/conformance tests.
3. Android and iOS implement optional clients without importing Ghif internals.
4. Ghif implements the server side and passes the same conformance suite.
5. Ghif calls VoxPipe through its provider-neutral processing adapter; VoxPipe does not acquire Ghif dependencies.

## Explicit non-goals for MVP

- Microservices, Kubernetes and distributed deployment complexity.
- Paid AI execution or paid SMS as a required CI dependency.
- Speech-to-Action, agent automation and workflow execution.
- Full enterprise multi-tenancy and organization billing.
- Mandatory cloud provider lock-in.
- Native SIM-call capture implementation in Ghif.

## Issue map

- #1 — G0 project foundation and modular-monolith delivery.
- #2 — standalone Remote Vault Contract repository/specification.
- #3 — license decision (MIT vs Apache-2.0).
- #13 — initial Go HTTP foundation (merged).
- #15 — PostgreSQL, migrations, Docker Compose and MinIO/S3 local infrastructure (merged in PR #24).\n- #17 — identity, OTP, sessions and device registry (implementation in progress).\n- #18 — recording ingestion (design prepared; implementation gated on #17).\n- #19 — durable processing and VoxPipe adapter (gated on #18).
