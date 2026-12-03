# Ghif architecture

**Implementation status (2026-12-03):** Ghif's Go modular-monolith core, PostgreSQL persistence, MinIO/S3 adapter, identity/devices, recording ingestion and validation, authorized media delivery, durable processing/outbox, optional managed worker, local account-deletion ledger and API/worker container images are implemented on `main`. Complete transcript result persistence is under PR #84 and has not passed exact-head acceptance yet. Provider-side erasure remains pending Ghif #68 / VoxPipe #304. This document defines architecture boundaries; it is not evidence of a production deployment.

## System boundary

Ghif is a Go modular monolith that exposes product APIs and exposes its Ghif-owned product APIs. The separate Remote Vault contract draft remains provisional and is not a stable or required v1 dependency. It owns user identity, device ownership, recording lifecycle, object storage orchestration, processing jobs and user-facing API projections.

Android and iOS are independent OSS clients. They know the Remote Vault Contract, not Ghif's internal modules. VoxPipe is an independent OSS processing engine and is called through a provider-neutral adapter.

```text
Android app / SDK ─┐
                   ├── Ghif API (optional provisional client contract) ── Ghif API / modular monolith
iOS app / Swift ───┘                                  │
                                                     ├── Identity & Sessions
                                                     ├── Device Registry
                                                     ├── Recording Lifecycle
                                                     ├── Ingestion / Integrity
                                                     ├── Storage Adapter ── MinIO / S3
                                                     ├── Durable Job Orchestrator
                                                     ├── VoxPipe Adapter ── VoxPipe Engine
                                                     ├── User-facing API projections
                                                     └── Audit / Retention / Deletion

Ghif persistence: PostgreSQL (metadata, jobs, audit, migrations)
Local development: Docker Compose + PostgreSQL + MinIO
```

## Module boundaries

- `identity`: OTP challenge/verification, sessions, refresh-token rotation, account lifecycle.
- `devices`: device registration, ownership, revocation and device audit.
- `recordings`: recording metadata and lifecycle state machine.
- `ingestion`: upload sessions, streaming/resume, validation, checksum and idempotency.
- `storage`: object-store interface and MinIO/S3 adapter.
- `jobs`: durable job/outbox, lease, retry, cancellation and dead-letter handling.
- `intelligence`: provider-neutral orchestration and VoxPipe adapter.
- `api`: authenticated projections for devices, recordings and processing status/results.
- `audit`: security events, retention, deletion propagation and traceability.

These are logical modules in one deployable application. Split into services only after measured scaling/ownership needs justify the operational cost.

## Persistence and object storage

PostgreSQL is the source of truth for users, devices, recording metadata, upload sessions, jobs, processing revisions, audit events and retention state. Audio objects live in MinIO/S3-compatible storage behind an interface. The API must not treat a client-provided filename, MIME type or checksum as trusted without validating content.

A successful upload response is returned only after the object is durably stored and the corresponding metadata transition is committed. Retries use an idempotency key and content hash; interrupted uploads resume from server-confirmed offsets/parts. Deletion must reconcile database state and object storage and retain an auditable tombstone where policy requires it.

## Identity and trust

- Phone OTP is an identity proofing step, not a high-assurance authenticator.
- Keep OTP provider integration behind an interface; Kavenegar is a candidate, not an architectural dependency.
- Store OTP challenge hashes, enforce short expiry and attempt limits, and rate-limit abuse.
- Access tokens are short-lived; refresh tokens rotate and can be revoked per device/session.
- Every device, recording and job query is authorized against its owner/tenant boundary.
- Never log OTPs, tokens, phone numbers, private audio, transcripts or signed object URLs.

## Processing integration

Ghif creates durable processing jobs and calls VoxPipe through a versioned provider-neutral adapter. Persist source recording revision, engine version, model/provider/config version, job state and derived artifact provenance. Retries must not create duplicate jobs or overwrite prior results. VoxPipe can be run independently and must not import Ghif packages or depend on Ghif identity.

## Deployment and MVP

The default local Compose stack runs the API, PostgreSQL and MinIO; processing is an opt-in separate worker profile. No Kubernetes, mandatory cloud services or paid model execution are required. Owner-managed SMS and VoxPipe service credentials are deployment-specific prerequisites for enabling those integrations; CI uses deterministic fakes. A successful CI or image publication is not a production deployment claim.
