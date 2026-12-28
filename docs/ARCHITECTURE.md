# GHif architecture

**Current baseline:** 2026-12-28. This document describes the current implementation boundary, not a production certification. The current protected `main` revision is recorded by GitHub; the published GHif API/worker image baseline remains `ca3bac746fd28566b8c4ec94a9407994fe6f8423`. Later main commits include documentation/governance changes and must not be confused with the runtime image source. See [release policy](operations/RELEASE_POLICY.md) and [roadmap](ROADMAP.md).

## Product boundary and ownership

GHif is a self-hostable Go modular monolith. It owns:
- User identity, OTP challenges, sessions, refresh-token rotation, device registration and authorization.
- Recording metadata, upload sessions, media validation, object lifecycle and authenticated media delivery.
- Durable processing jobs/outbox, worker leases/retries, VoxPipe dispatch and result reconciliation.
- Immutable transcript-result revisions, provenance, access audit, retention and deletion orchestration.

[VoxPipe](https://github.com/mojtaba-arvin/voxpipe) is an independently deployable audio-processing engine. It owns ingestion/workflow execution, model runtime, transcript generation and provider-specific state. GHif integrates only through the versioned VoxPipe Consumer API and a scoped service identity. GHif does not import VoxPipe internal packages/database models and does not forward end-user JWTs.

The optional Remote Vault contract is maintained separately. It is not required for the local recording/transcription path and its draft contract must not be described as a stable GHif API.

## Runtime topology

- **GHif API:** public application boundary, authentication, devices, recording upload/finalization, media retrieval, processing status/results and optional telemetry/push/Remote Vault projections.
- **GHif worker:** separate process; polls durable work and communicates with VoxPipe. It is optional in standalone Compose and included in the integrated local product stack.
- **PostgreSQL:** durable GHif metadata, identity, recordings, processing jobs/outbox, transcript results and audit/deletion state.
- **S3-compatible object storage:** recording bytes and staged uploads. MinIO is the local Compose default.
- **VoxPipe API and workers:** separate internal services with their own PostgreSQL, staging/object storage and model-cache volume in the local product topology.

The default standalone Compose stack starts GHif API, PostgreSQL and MinIO. It does not enable authentication or processing. The integrated product stack is a distinct topology: `compose.product.yaml` plus `scripts/product_dev.py` starts both GHif and VoxPipe with isolated data stores, private service networks, ephemeral secrets and a local-only OTP sink. Only GHif API is host-published on loopback. Android and iOS are native clients, not containers.

## Request and processing lifecycle

1. A mobile client authenticates with GHif and receives a GHif access/refresh token pair. OTP is delivered by the configured operator-owned provider; the disposable local product stack uses its isolated local OTP sink instead of SMS.
2. The authenticated owner/device creates an upload session and uploads bounded parts. GHif validates media format, size, duration and content digests; client metadata is not trusted as proof.
3. Finalization stores verified recording metadata and creates durable processing work. Upload completion is not transcript completion.
4. The worker leases work, reads verified audio bytes from GHif storage and calls VoxPipe Consumer API v1 with a stable idempotency key and scoped service identity. It does not pass MinIO object keys or user JWTs to VoxPipe.
5. The worker reconciles ambiguous responses and retries under a bounded attempt/lease policy. It retrieves the immutable, tenant-scoped transcript result, validates source provenance and persists the complete result in GHif.
6. Only after durable result persistence does GHif mark processing successful. The client reads status and result through GHif endpoints, not VoxPipe endpoints.

## Security and tenant isolation

- User-facing reads and mutations are scoped to authenticated user/device ownership; revoked or cross-tenant access fails closed.
- Production authentication uses Ed25519-signed GHif tokens and a trusted HTTPS JWKS configuration. The active signing private key stays with GHif; public verification keys are exposed through the JWKS route.
- OTP and refresh-token peppers are independent secrets. Production OTP requires an operator-configured supported delivery provider. The local OTP file sink is accepted only in local runtime and is not a production fallback.
- Worker-to-VoxPipe credentials are distinct from end-user credentials. Tenant identity is derived from the verified service credential/mapping, not a caller-supplied tenant field.
- Missing provider URL, identity, tenant mapping or required scopes cause configuration failure or fail-closed processing; GHif must not guess a tenant or silently fall back.
- Logs and evidence must not contain OTPs, bearer tokens, private keys, raw audio, transcript bodies, signed object URLs or phone numbers.

## Data lifecycle, privacy and recovery

GHif controls original recording metadata and media lifecycle. Deletion orchestration distinguishes GHif local cleanup, VoxPipe local erasure, external provider erasure, backup expiry and legal holds. A local erasure receipt is not evidence of external-provider deletion or backup expiry. Unresolved external references remain pending/exception states rather than being reported as fully deleted.

Restore-time privacy reconciliation uses the independent signed tombstone register and requires verification before API/workers start when reconciliation is configured. Follow [backup/restore](operations/BACKUP_RESTORE.md), [restore reconciliation](operations/RESTORE_RECONCILIATION.md) and [tombstone register](operations/TOMBSTONE_REGISTER.md) for production procedures. CI restore drills are not measured production RPO/RTO evidence.

## Optional capabilities

These features are independently configured and must not be treated as prerequisites for the core local recording/transcription path:
- Mobile telemetry ingestion and operator KPI query.
- APNs/FCM push-token lifecycle (token registration is not proof of push delivery).
- Remote Vault projections and security alert webhook.
- Credentialed external provider dispatch beyond the local VoxPipe model path.

## Deployment and operational boundaries

GHif is a modular monolith, not a GHif microservice fleet. API and worker are separate processes built from one source revision. GHCR images are published for amd64/arm64 with immutable digests, SBOM and provenance. The production Compose override selects digest-pinned images and production runtime/auth settings; it does not provision managed PostgreSQL, managed S3, TLS ingress, secrets management, monitoring or backup infrastructure. Those are operator responsibilities and must be completed using the [deployment guide](operations/DEPLOYMENT_GUIDE.md) before production traffic.

## Mobile/API contract

The canonical client-facing HTTP contract is [MOBILE_CLIENT_API_V1.yaml](contracts/MOBILE_CLIENT_API_V1.yaml) (OpenAPI 3.1). It describes mobile-facing operations, schemas and errors. It is not a complete catalogue of internal or conditionally mounted operator routes. Import it into Swagger Editor or Postman to inspect request and response models. The separate telemetry contract is [MOBILE_TELEMETRY_V1.yaml](contracts/MOBILE_TELEMETRY_V1.yaml).

## Acceptance boundary

The local GHif + VoxPipe stack has a real local Faster-Whisper E2E path and CI evidence. That does not establish:
- Native iOS end-to-end acceptance and independent security review.
- Real Kavenegar SMS delivery in an owner-controlled account.
- Production OIDC/service credential rollout or real external provider dispatch.
- Provider-side erasure, off-host backup expiry, measured production RPO/RTO or operational incident response.
- App Store/Play Store publication or physical-device certification.

Use [Roadmap](ROADMAP.md) for the current dated state and evidence. Keep these acceptance boundaries explicit in release and deployment claims.
