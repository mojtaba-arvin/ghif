# Ghif roadmap (2026-12)

**Live status:** #18 recording ingestion, #35 independent media validation and #34 authorized media delivery are merged to main. #19 has an optional durable processing/outbox and VoxPipe Consumer adapter scaffold in PR #43; it is not connected to recording finalization, not started by cmd/ghif and not production-operational. MIT remains unchanged. Remote Vault #2 remains provisional and is not required for local self-hosting or mobile clients.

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
- [ ] Explicit account deletion and complete privacy/data-retention controls.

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

- [x] Durable processing job and transactional outbox schema (migration 000023) in PR #43.
- [x] Owner/device-scoped explicit enqueue requires uploaded, non-deleted recordings with #35 validation state accepted.
- [x] Lease-fenced claims, stale lease recovery, provider-session persistence, status polling and bounded retry/backoff scaffold.
- [x] Provider-neutral interface and HTTP adapter using only VoxPipe's versioned public Consumer API; sends actual audio bytes, never storage keys or URLs.
- [ ] Complete exact-head CI and merge PR #43.
- [ ] Implement and wire a Ghif storage-backed VerifiedMediaSource after #35's accepted contract is stable.
- [ ] Configure owner-authorized VoxPipe service credentials and verified tenant mapping; do not guess tenant IDs or reuse user JWTs.
- [ ] Add an explicitly managed worker process/command and operational controls; keep it disabled by default.
- [ ] Add processing status/result retrieval, transcript/derived-artifact persistence and end-to-end restart/retry tests.
- [ ] Only after validation and provider contracts are stable, decide whether to enqueue automatically after finalization. Do not merge this into upload finalization prematurely.

**Exit:** a configured self-hosted Ghif deployment can dispatch accepted recordings to a configured VoxPipe endpoint, retry/reconcile safely and expose results without duplicate processing. The current scaffold does not yet meet this exit.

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
- #2 — standalone Remote Vault contract; provisional.
- #3 — MIT license; unchanged.
- #11 — required CI policy gate on protected main; live ruleset configured, enforcement evidence still tracked.
- #14 — HTTP foundation; merged.
- #15 — PostgreSQL, migrations, Compose and MinIO/S3 infrastructure; merged.
- #17 — identity, OTP, sessions and device registry; merged.
- #18 — recording ingestion; merged.
- #19 — durable processing and VoxPipe adapter; scaffold in PR #43, exact-head CI pending.
- #34 — authorized media delivery; merged.
- #35 — independent media validation and verified metadata; merged.
