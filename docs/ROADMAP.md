# Ghif roadmap (2026-12)

**Live status (2026-12-04):** The core self-hosted modular-monolith path is merged: identity/device lifecycle, resumable recording ingestion, validated and authorized media, durable processing/outbox, optional managed worker and VoxPipe OIDC adapter, tenant-safe transcript result persistence/API, account-local cleanup, non-root multi-architecture container images with SBOM/provenance, and paired disposable PostgreSQL/object-store restore tests. The latest `main` is `884619c232b517540c5a983b3e265f69ddc0910b`. There are no open pull requests. The remaining Ghif acceptance gates are #88 (restore-time tombstone replay), #68 (provider-side deletion/backup retention evidence), and #91 (real credentialed dispatch in an operator-controlled deployment). The standalone Remote Vault draft and its conformance work belong to [remote-vault-contract](https://github.com/mojtaba-arvin/remote-vault-contract), not Ghif runtime scope. Local/fake-provider tests are not production deployment evidence; no provider erasure, paid execution, or production RPO/RTO is claimed.

## Execution waves (2026-12-04)

- **Wave A — independent external acceptance:** #68 (VoxPipe provider-retention/receipt contract) and #91 (operator-controlled real dispatch smoke) can progress independently. Both require evidence from separately operated systems; Ghif code must fail closed and retain truthful pending/exception states until that evidence exists.
- **Wave B — local privacy recovery:** #88 is the next Ghif implementation priority. Its merged signed register and verification CLI are prerequisites, not completion. Implement write-before-delete integration, restore plan/apply replay, legal-hold-aware reconciliation receipts, and disposable PostgreSQL/MinIO recovery tests.
- **Wave C — project umbrella and contract handoff:** #1 tracks the above gates; #2's standalone contract draft is already published externally and remaining conformance/security tasks are owned by that repository. Do not block Ghif local self-hosting on Remote Vault stable-v1 approval.



## Product goal

Ghif is a self-hostable Go modular-monolith backend/control plane. It owns identity, devices, recording metadata and lifecycle, validated media storage and delivery, and optional processing orchestration.

Android and iOS remain independent clients. Ghif does not require mobile implementation details or Remote Vault adoption. VoxPipe remains an independent speech-processing engine called only through its versioned public Consumer API. Ghif owns account, device, recording and orchestration behavior.

## G0 — Repository and architecture foundation

- [x] Go HTTP foundation, structured logging, health/readiness endpoints and graceful shutdown (#14).
- [x] PostgreSQL, ordered SQL migrations, local Compose and MinIO/S3-compatible storage (#15).
- [x] Identity, OTP challenge/verification, refresh-token rotation and device registry (#17).
- [x] Local-only environment examples, no paid cloud dependency and no real SMS in CI.
- [x] Verify strict required-check enforcement in the live main ruleset with an empty bypass list (#11; ruleset 28536595).
- Keep MIT license unchanged (#3); Remote Vault #2 remains provisional.

**Exit:** a clean checkout starts PostgreSQL/MinIO locally and runs deterministic tests without paid services or production secrets.

## G1 — Identity and devices (merged)

- [x] E.164 phone identity and OTP challenge/verify lifecycle.
- [x] Provider-neutral OTP delivery, test-only fake and opt-in owner-configured Kavenegar adapter.
- [x] Keyed OTP verifiers, expiry, attempt limits, resend cooldown and rate limits.
- [x] EdDSA access-token validation, opaque refresh-token rotation/reuse detection and session/device registry.
- [x] Device registration, ownership and revocation.
- [x] Merge Ghif PR #78: receipt-based account deletion, immediate session/device revocation, local cleanup scheduling and truthful provider-pending state.
- [ ] Complete Ghif PR #84 privacy follow-up: in-flight provider-reference fencing, operator-managed legal holds, explicit retention-exception state, held-result preservation and restart/retry/cross-tenant tests. Provider-side erasure remains tracked by #68 / VoxPipe #304; backup deletion-tombstone replay remains an operator limitation.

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
- [x] Merge VoxPipe PR #305: tenant-scoped versioned result endpoint, immutable revision pinning, bounded pagination and dedicated `transcript:result:read` scope; exact-head API/PostgreSQL, storage and backup/restore checks passed.
- [ ] Complete Ghif PR #84: result paging/revision pinning, immutable normalized result persistence, canonical hash verification, authenticated owner/device result API and success only after durable persistence (#45 / #67). Implementation is present on the branch; exact-head CI remains pending.
- [ ] Complete Ghif PR #84 Compose acceptance: API/worker readiness health checks, default-profile isolation, processing-profile fail-closed behavior, restart/lease recovery, retries, cancellation and cross-user denial.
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
- #2 — standalone Remote Vault contract; internal provisional draft merged in PR #82. Standalone repository name/license and conformance require owner approval; no stable/published v1.
- #3 — MIT license; unchanged.
- #11 — required CI policy gate on protected main; live ruleset configured, enforcement evidence still tracked.
- #14 — HTTP foundation; merged.
- #15 — PostgreSQL, migrations, Compose and MinIO/S3 infrastructure; merged.
- #17 — identity, OTP, sessions and device registry; merged.
- #18 — recording ingestion; merged.
- #19 — durable processing and VoxPipe adapter; scaffold PR #44 merged, end-to-end completion tracked by #45.
- #45 — verified media enqueue merged in PR #62; managed worker runtime merged in PR #73; result integration and Compose acceptance are in Ghif PR #84, exact-head CI pending.
- #46 — local revocation/cleanup merged in PR #78; operator legal holds and in-flight deletion fencing are in PR #84. Provider erasure and backup deletion-tombstone replay remain unresolved.
- #47 — operator backup/restore runbook; merged (PRs #56/#61).
- #49 — disposable paired restore drill; merged; CI-only evidence, no production RPO/RTO claim.
- #67 — VoxPipe Consumer API completed by merged PR #305; Ghif result persistence/client integration is in PR #84, exact-head CI pending.
- #68 — provider-side erasure receipts and backup-retention guarantees; cross-repository VoxPipe #312 remains open. VoxPipe #304 is the local erasure lifecycle; it was reopened because Draft PR #318 still fails exact-head Go/Python/PostgreSQL integration.
- #71 — non-root API/worker images, default self-hosted Compose stack and multi-architecture GHCR/SBOM/provenance merged in PRs #75/#85. API/worker Compose readiness and fail-closed profile verification are in PR #84; actual operator deployment remains unverified.
- #34 — authorized media delivery; merged.
- #35 — independent media validation and verified metadata; merged.
