# Ghif

Ghif is a self-hostable Go modular-monolith backend/control plane. It owns identity, devices, recording metadata and lifecycle, object-storage coordination and optional durable processing orchestration.

Android and iOS remain independent clients. VoxPipe remains an independently deployable audio-processing engine; Ghif will integrate with it only through its documented versioned public Consumer API. No mobile implementation details or Ghif account/device business logic belong in VoxPipe.

## Current implementation status

Merged on `main`:
- Go modular-monolith HTTP API, structured logging, health/readiness endpoints and graceful shutdown.
- PostgreSQL connection pooling, ordered migrations and MinIO/S3-compatible object storage.
- Phone identity, OTP challenges, sessions/refresh-token rotation and device registry.
- Authenticated, bounded, resumable recording uploads, SHA-256 verification, lifecycle state and cleanup ledger (#18).
- Independent RIFF/WAVE PCM validation and verified media metadata (#35).
- Authenticated owner/device-scoped streaming media retrieval (#34).
- Durable processing jobs/outbox, lease-fenced worker scaffold, storage-backed verified media and atomic enqueue (#19, PRs #44/#62).
- Authenticated owner/device-scoped processing status API (PR #70).
- Tenant-scoped VoxPipe OIDC service authentication, separate optional worker process, bounded concurrency and processing Compose profile (PR #73).
- Receipt-based account deletion, immediate session/device revocation and truthful `provider_pending` state (PR #78).
- Non-root API/worker images, default local Compose stack, multi-architecture `linux/amd64` and `linux/arm64` GHCR publication, SBOM and provenance attestations (PRs #75/#85; publish workflow #47000160336 succeeded).
- Paired disposable PostgreSQL/object-store backup/restore drill and operator runbook (#49/#47).

Under implementation:
- Tenant-safe transcript result retrieval and immutable result persistence is implemented in [PR #84](https://github.com/mojtaba-arvin/ghif/pull/84), using VoxPipe PR #305's versioned Consumer API and `transcript:result:read` capability. Exact-head acceptance is pending; provider completion alone never means Ghif processing succeeded.
- PR #84 adds in-flight provider-reference fencing, operator-managed legal holds, explicit `retention_exception` status and deferred result erasure, plus exact-head Go/race/integration coverage for result integrity, cross-tenant access, deletion races and legal holds. API/worker Compose readiness and fail-closed profile checks are also included; final exact-head CI is pending. Real provider dispatch still requires owner-managed OIDC credentials and a verified tenant mapping; CI uses deterministic fake providers.
- Provider-side erasure and retention remain pending Ghif #68 / VoxPipe #304. Ghif preserves unknown in-flight provider outcomes and legal-hold references, but accounts remain `provider_pending` or `retention_exception` until a verifiable provider receipt exists.
- Issue #71 remains open for final exact-head worker-profile/release acceptance; published images and a successful publish workflow do not prove a real deployment.

Not implemented:
- Verifiable provider-side erasure receipts and backup-retention guarantees (#68 / VoxPipe #312); VoxPipe #304's local erasure PR #318 remains Draft with failing exact-head integration checks.
- Independent deletion-tombstone replay for backups restored from a point before a deletion request; backup retention is currently operator-managed and does not prove cryptographic erasure.
- Additional media containers/codecs, transcoding, speech recognition and forced alignment.
- Stable Remote Vault v1 compatibility. PR #82 merged only an internal draft; issue #2 remains open for a separately versioned public contract. It is explicitly not stable/published and is not required for local self-hosting.

The legacy `recordings.duration_ms` remains a client-declared hint. Only `recording_media_validations.verified_duration_ms` is independently derived from accepted media. `uploaded` means object bytes are durably stored, integrity-verified and accepted by the configured media validator; it never means processing succeeded.

## Local self-hosted development

Requirements: Go 1.24+, Docker Engine and Docker Compose.

1. Copy the local-only example configuration and start the API, PostgreSQL and MinIO from the production-style non-root images:

   ```sh
   cp .env.example .env
   docker compose up -d --build
   ```

2. Verify process health and configured dependency readiness:

   ```sh
   curl --fail http://localhost:8080/healthz
   curl --fail http://localhost:8080/readyz
   ```

3. For explicit migration diagnostics, contributors with Go installed may still load `.env` and run `make migrate-up`. The API applies pending migrations at startup; Go is not required for normal local startup.

The API applies pending migrations at startup when PostgreSQL is configured; `make migrate-up` is provided for explicit setup/deploy workflows. Compose persists database and object bytes in named volumes. `docker compose down` preserves them; `docker compose down -v` permanently deletes them.

### Authentication and recording routes

Identity is disabled by default. When `GHIF_AUTH_ENABLED=false`, identity/device/recording routes are not mounted; the local database and object-store services remain usable for development and tests.

To enable authenticated APIs, the deployment owner must provide independent base64-encoded secrets for the OTP verifier pepper, refresh-token pepper and Ed25519 access-token private key, plus key ID, issuer and audience. The current runtime configuration requires the owner-configured Kavenegar delivery provider and its API key/template. Do not put real secrets in this repository or commit `.env`. CI uses deterministic fake delivery and does not send SMS. If you do not have owner-authorized SMS credentials, leave authentication disabled; do not substitute invented credentials.

Recording ingestion is mounted only when authentication, PostgreSQL and S3-compatible object storage are configured. Default server-side limits are 512 MiB per recording, 8 MiB per part, 64 parts, 24-hour upload-session TTL, 90-day retention and a 4-hour cap on the client-declared duration hint. Limits can be changed through the `GHIF_RECORDING_*` environment variables; the server enforces them regardless of client input.

See [Local development](docs/LOCAL_DEVELOPMENT.md) for configuration, integration-test setup, persistence warnings and troubleshooting.

## Development checks

```sh
make fmt-check
go mod verify
go test -race ./...
go vet ./...
```

PostgreSQL/MinIO integration tests use disposable local services. They do not require paid cloud infrastructure, real SMS or production credentials.

## Architecture and delivery

- [Architecture](docs/ARCHITECTURE.md)
- [Delivery roadmap](docs/ROADMAP.md)
- [Local development](docs/LOCAL_DEVELOPMENT.md)
- [Container deployment, image verification, upgrade and rollback](docs/CONTAINERS.md)
- [Recording ingestion state machine and contract](docs/design/RECORDING_INGESTION_DESIGN.md)
- [Media validation contract](docs/design/MEDIA_VALIDATION_CONTRACT.md)
- [Media delivery contract](docs/design/MEDIA_DELIVERY_CONTRACT.md)
- [Processing orchestration design](docs/design/PROCESSING_ORCHESTRATION_DESIGN.md)
- [Processing worker implementation and limitations](docs/design/PROCESSING_WORKER_IMPLEMENTATION.md)
- [Issue #1 — product foundation](https://github.com/mojtaba-arvin/ghif/issues/1)
- [Issue #15 — PostgreSQL and MinIO](https://github.com/mojtaba-arvin/ghif/issues/15)
- [Issue #17 — identity and devices](https://github.com/mojtaba-arvin/ghif/issues/17)
- [Issue #18 — recording ingestion](https://github.com/mojtaba-arvin/ghif/issues/18)
- [Issue #19 — durable processing](https://github.com/mojtaba-arvin/ghif/issues/19)
- [Issue #34 — authorized media delivery](https://github.com/mojtaba-arvin/ghif/issues/34)
- [Issue #35 — verified media metadata](https://github.com/mojtaba-arvin/ghif/issues/35)
- [Issue #45 — end-to-end processing runtime and result API](https://github.com/mojtaba-arvin/ghif/issues/45)
- [Issue #46 — account deletion and privacy lifecycle](https://github.com/mojtaba-arvin/ghif/issues/46)
- [Issue #47 — backup/restore runbook](https://github.com/mojtaba-arvin/ghif/issues/47)
- [Issue #49 — automated paired restore drill](https://github.com/mojtaba-arvin/ghif/issues/49)
- [Issue #67 — tenant-safe processing result retrieval](https://github.com/mojtaba-arvin/ghif/issues/67)
- [Issue #68 — provider-side erasure and retention](https://github.com/mojtaba-arvin/ghif/issues/68)
- [Issue #71 — production Docker images and full Compose deployment](https://github.com/mojtaba-arvin/ghif/issues/71)

## Governance and license

The repository remains MIT. Issue #3 is an owner decision; no license change is implied. Issue #2's Remote Vault contract remains provisional and is not a prerequisite for the local backend.

- [Branch naming policy](docs/governance/branch-naming.md)
- [Commit message policy](docs/governance/commit-messages.md)

Kubernetes, microservices, mandatory cloud services, paid model execution and a dashboard are not part of this implementation phase.
