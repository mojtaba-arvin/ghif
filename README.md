# Ghif

Ghif is a self-hostable Go modular-monolith backend/control plane. It owns identity, devices, recording metadata and lifecycle, object-storage coordination and optional durable processing orchestration.

Android and iOS remain independent clients. VoxPipe remains an independently deployable audio-processing engine; Ghif will integrate with it only through its documented versioned public Consumer API. No mobile implementation details or Ghif account/device business logic belong in VoxPipe.

## Current implementation status

Merged on `main`:
- Go HTTP foundation, structured logging, health/readiness endpoints and graceful shutdown.
- PostgreSQL connection pooling, ordered SQL migrations and readiness checks.
- Provider-neutral object-storage interface and MinIO/S3-compatible adapter.
- Persisted phone identity, OTP challenges, sessions/refresh-token rotation and device registry.
- Authenticated, bounded, resumable recording uploads, SHA-256 verification, PostgreSQL lifecycle state and cleanup ledger (#18).
- Independently parsed WAV/PCM media validation and verified metadata (#35).
- Authenticated user/device-scoped streaming media retrieval and download (#34).

Merged on `main` (December 2026):
- Go HTTP API foundation, structured logging, health/readiness endpoints and graceful shutdown.
- PostgreSQL connection pooling, ordered SQL migrations and local Docker Compose with MinIO/S3-compatible storage.
- Phone identity, OTP challenges, sessions/refresh-token rotation and device registry.
- Authenticated, bounded, resumable recording uploads, SHA-256 verification, PostgreSQL lifecycle state and cleanup ledger (#18).
- Independent RIFF/WAVE PCM validation and verified media metadata (#35).
- Authenticated user/device-scoped streaming media retrieval and download (#34).
- Durable processing jobs/outbox and lease-fenced worker/provider scaffold (#19, PR #44).
- Storage-backed VerifiedMediaSource and atomic enqueue in the same transaction as recording finalization (#45, PR #62).
- Disposable paired PostgreSQL/object-store backup-and-restore drill (#49) and the self-hosted backup/restore runbook (#47, PRs #56/#61).

Merged on `main`:
- Authenticated owner/device-scoped local processing status API (PR #70).
- Tenant-scoped VoxPipe OIDC service authentication, separately managed worker process, bounded concurrency, provider readiness gate, graceful shutdown and opt-in processing Compose profile (PR #73).
- Non-root, static API/worker images and default local Compose API + PostgreSQL + MinIO stack; exact-head image builds and Compose smoke are part of the protected PR policy gate (PR #75).

Under implementation:
- Complete transcript/result retrieval and persistence. VoxPipe PR #305 adds the tenant-safe result endpoint and dedicated `transcript:result:read` scope; Ghif integration and end-to-end acceptance remain open (#45 / #67).
- Complete transcript/result retrieval and persistence is under PR #84, integrating VoxPipe PR #305's tenant-safe result endpoint and dedicated `transcript:result:read` capability. Exact-head acceptance is pending; no live provider transcription is claimed without owner-managed OIDC credentials and tenant mapping.
- Local account revocation, session/device invalidation and cleanup ledger are merged (PR #78). Provider-side erasure remains pending Ghif #68 / VoxPipe #304; accounts with provider references stay `provider_pending`.
- Multi-architecture GHCR publication, SBOM/provenance attestations and digest-pinned production deployment are being added under Issue #71. Existing PR #75 already delivered non-root API/worker images and the local Compose stack; a merged build is not itself a published release.

Not implemented yet:
- Verifiable provider-side erasure and retention completion (#68 / VoxPipe #304).
- Additional media containers/codecs, transcoding, speech recognition and forced alignment.
- Remote Vault v1 compatibility. Its draft remains provisional and is not required for local self-hosting.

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
