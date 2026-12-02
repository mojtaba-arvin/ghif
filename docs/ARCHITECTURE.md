# Ghif architecture (proposed)

**Status:** proposed architecture; no production implementation is present yet.

## System boundary

Ghif is a Go modular monolith that exposes product APIs and implements the server side of the Remote Vault Contract. It owns user identity, device ownership, recording lifecycle, object storage orchestration, processing jobs and dashboard-facing APIs.

Android and iOS are independent OSS clients. They know the Remote Vault Contract, not Ghif's internal modules. VoxPipe is an independent OSS processing engine and is called through a provider-neutral adapter.

```text
Android app / SDK ─┐
                   ├── Remote Vault Contract v1 ── Ghif API / modular monolith
iOS app / Swift ───┘                                  │
                                                     ├── Identity & Sessions
                                                     ├── Device Registry
                                                     ├── Recording Lifecycle
                                                     ├── Ingestion / Integrity
                                                     ├── Storage Adapter ── MinIO / S3
                                                     ├── Durable Job Orchestrator
                                                     ├── VoxPipe Adapter ── VoxPipe Engine
                                                     ├── Dashboard / Search API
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
- `dashboard`: API projections for devices, recordings, processing and search.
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

Start with a single local Compose stack. No AWS resources, production credentials, paid SMS, paid model API or Kubernetes are required to complete G0–G2. A self-hosted deployment is the first operational target; cloud adapters remain optional.
