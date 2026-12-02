# Ghif roadmap (2026-12)

**Live status (2026-12-03):** #18 recording ingestion, #35 media validation, #34 authorized media delivery, #47 backup/restore runbook, #49 disposable paired PostgreSQL/object-store restore drill, owner-scoped processing status API (#70), managed worker/OIDC runtime (PR #73) and non-root API/worker images with default local Compose stack (PR #75) are merged to main. PR #44 delivered the durable processing/outbox scaffold; PR #62 added storage-backed verified media and atomic enqueue during recording finalization. Complete transcript result retrieval remains open: VoxPipe PR #305 adds the tenant-scoped result API and Ghif #45 integration is next. Ghif PR #78 implements local account revocation/cleanup; provider-side erasure remains dependent on #68 / VoxPipe #304. Remote Vault #2 has a draft package under review only; standalone repository name/license remain owner decisions. MIT remains unchanged.

## Product goal

Ghif is a self-hostable Go modular-monolith backend/control plane. It owns identity, devices, recording metadata and lifecycle, validated media storage and delivery, and optional processing orchestration.

Android and iOS remain independent clients. Ghif does not require mobile implementation details or Remote Vault adoption. VoxPipe remains an independent speech-processing engine called only through its versioned public Consumer API. Ghif owns account, device, recording and orchestration behavior.

## G0 — Repository and architecture foundation

- [x] Go HTTP foundation, structured logging, health/readiness endpoints and graceful shutdown (#14).
- [x] PostgreSQL, ordered SQL migrations, local Compose and MinIO/S3-compatible storage (#15).
- [x] Identity, OTP challenge/verification, refresh-token rotation and device registry (#17).
- [x] Local-only environment examples, no paid cloud dependency and no real SMS in CI.
- [ ] Verify actual required-check enforcement in the live main ruleset and retain an empty bypass list (#11).
- Keep MIT license unchanged (#3); Remote Vault #2 remains provisional.

**Exit:** a clean checkout starts PostgreSQL/MinIO locally and runs deterministic tests without paid services or production secrets.

## G1 — Identity and devices (merged)

- [x] E.164 phone identity and OTP challenge/verify lifecycle.
- [x] Provider-neutral OTP delivery, test-only fake and opt-in owner-configured Kavenegar adapter.
- [x] Keyed OTP verifiers, expiry, attempt limits, resend cooldown and rate limits.
- [x] EdDSA access-token validation, opaque refresh-token rotation/reuse detection and session/device registry.
- [x] Device registration, ownership and revocation.
- [ ] Merge Ghif PR #78 after exact-head integration, race and policy checks; it adds receipt-based account deletion, immediate session/device revocation, local cleanup scheduling and a provider-pending state. Provider-side erasure/retention remains tracked by #68 / VoxPipe #304.

## G2 — Recording ingestion, validation and media delivery

- [x] Streaming upload sessions, resumable chunks, bounded sizes/timeouts and PostgreSQL lifecycle/cleanup ledger (#18; merge commit 1ff689b26872bec1aec35057511c87aa46a993c8).
- [x] Finalization means durable object storage, integrity verification and committed metadata; it never means processing succeeded.
- [x] Independent media parsing and verified metadata/state (#35; PR #37 merge commit 5fc599a369134382e6285ec3289c230036f96de4).
- [x] Initial supported media scope is RIFF/WAVE PCM only. Client MIME/duration remain untrusted declarations; verified duration is parsed independently.
- [x] Authenticated user/device-scoped media streaming and download (#34; PR #39 merge commit aa0acc7f46fb70956b81958a2b210c94a7fa4808).
- [x] Missing/corrupt/deleted assets fail closed. Delivery pre-verifies object size/SHA, streams with bounded memory and holds a shared DB lock until response completion/cancellation.
- [ ] Additional containers/codecs, range requests, transcoding and derived media variants.

**Exit:** recordings can be uploaded, independently validated, retrieved under authorization and deleted without requiring processing or VoxPipe.

## G3 — Durable processing and VoxPipe adapter

- [x] Durable processing job and transactional outbox schema (migration 000023) in PR #44.
- [x] Lease-fenced claims, stale-lease recovery, provider-session persistence, status polling and bounded retry/backoff scaffold.
- [x] Provider-neutral interface and HTTP adapter using only VoxPipe's versioned public Consumer API; sends actual audio bytes, never storage keys or URLs.
- [x] Storage-backed VerifiedMediaSource resolves only by recording/user/device IDs and verifies object size, SHA-256 and accepted WAV validation (PR #62).
- [x] Recording finalization inserts the processing job and outbox atomically with the uploaded-state transition; replay remains idempotent (PR #62).
- [x] Add an explicitly managed worker process with bounded concurrency, graceful shutdown, health/readiness and opt-in processing Compose profile (PR #73). Processing remains disabled by default.
- [x] Add authenticated owner/device-scoped local processing status API (PR #70).
- [ ] Merge VoxPipe PR #305 after exact-head Go/PostgreSQL and full policy checks; it adds tenant-scoped transcript result retrieval with a dedicated least-privilege scope.
- [ ] Merge the Ghif result-retrieval branch after #78 and exact-head CI; it adds pinned result paging, source SHA re-verification, atomic result persistence/job success, authenticated user/device-owned result API, and result purging on recording/account deletion (#45 / #67).
- [ ] Complete end-to-end Compose acceptance covering real MinIO bytes, fake provider dispatch, restart/lease recovery, retries, cancellation and cross-user denial.
- [ ] Configure real VoxPipe credentials/tenant mapping only in an operator environment; never commit or fabricate credentials.

**Exit:** a self-hosted operator can explicitly enable a managed worker, dispatch accepted recordings to a configured VoxPipe endpoint, recover/retry safely and retrieve authorized results. The current implementation does not yet meet this exit.

## G4 — Product APIs and operational completeness (later)

- User-owned device and recording list/detail APIs.
- Upload and processing status, transcript/insights availability.
- Search, pagination and filters with tenant authorization.
- Retention, deletion, export and account controls.
- Auditable user-visible errors and operational diagnostics.

## G5 — Security, reliability and release

- Threat model, authorization/tenant isolation, abuse and rate-limit tests.
- Backup/restore drill and measured RPO/RTO only when verified.
- Object-store lifecycle and deletion verification.
- Observability, alerting, cost controls and incident/runbook.
- Versioned self-hosted release with migration upgrade/rollback guide.
- Multi-tenant operational hardening only when a concrete deployment requires it.

## Explicit non-goals for MVP

- Microservices, Kubernetes and distributed deployment complexity.
- Paid AI execution or paid SMS as a required CI dependency.
- Speech-to-Action, agent automation and workflow execution.
- Full enterprise billing and organization management.
- Mandatory cloud provider lock-in or mobile-client coupling.
- Stable Remote Vault v1 before explicit owner approval.

## Issue map

- #1 — project foundation and modular-monolith delivery.
- #2 — standalone Remote Vault contract; draft package under PR #77. Standalone repository name/license require owner approval.
- #3 — MIT license; unchanged.
- #11 — required CI policy gate on protected main; live ruleset configured, enforcement evidence still tracked.
- #14 — HTTP foundation; merged.
- #15 — PostgreSQL, migrations, Compose and MinIO/S3 infrastructure; merged.
- #17 — identity, OTP, sessions and device registry; merged.
- #18 — recording ingestion; merged.
- #19 — durable processing and VoxPipe adapter; scaffold PR #44 merged, end-to-end completion tracked by #45.
- #45 — verified media enqueue merged in PR #62; managed worker runtime merged in PR #73; transcript result retrieval/persistence and end-to-end acceptance remain open.
- #46 — local account revocation and cleanup lifecycle under PR #78; provider-side erasure remains open under #68 / VoxPipe #304.
- #47 — operator backup/restore runbook; merged (PRs #56/#61).
- #49 — disposable paired restore drill; merged; CI-only evidence, no production RPO/RTO claim.
- #67 — deterministic tenant-safe transcript result retrieval; cross-repository VoxPipe PR #305 adds the Consumer API endpoint; Ghif result persistence/client integration remains open.
- #68 — provider-side erasure and retention guarantees; cross-repository VoxPipe #304.
- #71 — non-root API/worker images and default self-hosted Compose stack merged in PR #75; registry publication and release attestations remain open.
- #34 — authorized media delivery; merged.
- #35 — independent media validation and verified metadata; merged.
