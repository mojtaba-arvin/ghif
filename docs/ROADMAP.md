# Ghif roadmap (2026-12)

**Status:** Go HTTP foundation (#14), PostgreSQL/migrations/MinIO infrastructure (#15) and identity/OTP/device registry (#17) are merged. #17 merge commit: `2a896af33bfcd7f82e41276bbde554fd2495f4cb`. Recording ingestion is under exact-head CI in replacement PR #32 on `feat/issue-18-recording-ingestion-reconstruction` (migrations 000012–000021, authenticated upload/finalization/cleanup APIs and sequenced lifecycle audit events). PR #27 remains open and untouched until #32 is equivalent and green. Processing (#19) has a separate design-only branch; implementation remains gated on #18 merging. MIT remains unchanged; #3 is still an owner decision.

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

## G1 — Identity and devices (merged)

- [x] Implement E.164 phone identity and OTP challenge/verify lifecycle (merged in PR #25; migrations 000003–000011).
- [x] Add provider-neutral OTP delivery, test-only fake and opt-in owner-configured Kavenegar adapter.
- [x] Store only keyed OTP verifiers; enforce expiry, attempt limits, resend cooldown and phone/IP/device rate limits.
- [x] Add EdDSA access-token validation, opaque refresh-token rotation/reuse detection and session/device registry.
- [x] Add device registration, ownership and revocation. Audit-event persistence remains deferred.
- Explicit account deletion and privacy/data-retention policy.

**Exit:** authenticated users can register/revoke devices with tests for replay, brute force, expiry and authorization boundaries.

## G2 — Recording metadata and ingestion (implementation in progress)

- Recording lifecycle state machine and metadata contract.
- [ ] Streaming upload session with resumable chunks, bounded sizes and timeouts (implemented in replacement PR #32; exact-head CI pending).
- [ ] MIME/container signature validation, declared-duration cap, SHA-256 integrity and idempotency (implemented in PR #32; duration remains a client-declared hint, not independently parsed).
- [x] Reuse the merged MinIO/S3-compatible Store adapter; local Compose MinIO is the integration-test target.
- [ ] Persist upload/session/part/cleanup state in PostgreSQL; mark uploaded only after object Head and SHA/size verification plus metadata commit (implemented in PR #32; CI pending).
- [ ] Retention, deletion, retry and DB-ledger-driven cleanup (implemented in PR #32; the Store has no List/multipart API).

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

1. Ghif's local/self-hosted backend proceeds independently; Remote Vault #2 is an optional separate contract and is not a prerequisite.
2. Android and iOS remain independent clients; they may later adopt a separately reviewed public contract without importing Ghif internals.
3. If/when #2 is owner-approved and licensed, add fixtures/OpenAPI/mock conformance tests for those clients.
4. Ghif calls VoxPipe through its provider-neutral processing adapter; VoxPipe does not acquire Ghif dependencies.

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
- #11 — require the actual CI policy gate on protected main (still open; current ruleset protects deletion/non-fast-forward only and does not require status checks).\n- #15 — PostgreSQL, migrations, Docker Compose and MinIO/S3 local infrastructure (merged in PR #24).\n- #17 — identity, OTP, sessions and device registry (merged in PR #25; commit 2a896af33bfcd7f82e41276bbde554fd2495f4cb).\n- #18 — recording ingestion (replacement PR #32; exact-head CI pending; original PR #27 left open).\n- #19 — durable processing and VoxPipe adapter (design only on design/issue-19-voxpipe-consumer-boundary; implementation gated on #18 merge and finalization API audit).
