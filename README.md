# Ghif

**Status (2026-12-02):** PostgreSQL/migrations/MinIO (#15) and identity/device foundations (#17) are merged. Recording ingestion is under CI in [PR #32](https://github.com/mojtaba-arvin/ghif/pull/32); do not treat it as available from `main` until that PR merges. Processing orchestration (#19) is design-only and remains gated on #18.

Ghif is a self-hostable Go modular-monolith backend/control plane. It owns identity, devices, recording metadata and lifecycle, object ingestion, retention/deletion and (planned) durable processing orchestration. It is independent of Android/iOS implementation details. VoxPipe remains an independently deployable processing engine.

## Product boundaries

- Mobile apps/SDKs remain local-first and independently useful. They do not import Ghif Go packages, database models or internal routes.
- Remote Vault #2 remains provisional; this repository does not publish a stable v1 client contract or require mobile integration.
- Ghif owns product identity, device authorization, recording lifecycle and processing-job semantics.
- VoxPipe owns speech processing behind its versioned public Consumer API. No VoxPipe internals or Ghif business logic belong in VoxPipe.
- MIT is the current license. Do not change it without explicit owner approval.

## Implemented foundations

Merged into `main`:
- Go 1.24 modular-monolith HTTP service, health/readiness endpoints and graceful shutdown.
- PostgreSQL connection pool and ordered, transactional SQL migrations.
- MinIO/S3-compatible object-store adapter behind `Put/Get/Head/Delete`.
- Identity/OTP challenge, access/refresh sessions, device registration/revocation and active-session checks.

In PR #32 (not yet merged):
- Device-bound authenticated recording sessions and bounded resumable parts.
- Recording migrations 000012–000021, integrity verification, idempotency, lifecycle audit and retryable object cleanup.
- Upload completion is distinct from processing completion.

## Self-hosted quickstart

Requires Go 1.24+, Docker Compose and a local Docker-compatible runtime.

```sh
git clone https://github.com/mojtaba-arvin/ghif.git
cd ghif
cp .env.example .env
docker compose up -d
set -a
. ./.env
set +a
make migrate-up
make run
```

The API listens on `:8080` by default:

```sh
curl -i http://localhost:8080/healthz
curl -i http://localhost:8080/readyz
```

PostgreSQL stores metadata; MinIO stores object bytes. Named Compose volumes persist across `docker compose down`. **`docker compose down -v` permanently deletes local database and object-store data.**

See [Local development and configuration](docs/LOCAL_DEVELOPMENT.md) for dependency setup, environment variables, migrations, tests and troubleshooting.

## Authentication and recording availability

Authentication is deliberately disabled in `.env.example` (`GHIF_AUTH_ENABLED=false`). In this mode, the HTTP service, database migrations, object storage and health endpoints run, but identity/device and recording routes are not mounted.

Enabling identity currently requires:
- PostgreSQL.
- Independent base64 OTP pepper, refresh-token pepper and Ed25519 private-key seed.
- Access-token key ID, issuer and audience.
- `GHIF_OTP_PROVIDER=kavenegar`, an owner-provided Kavenegar API key and verification template.

There is no runtime local/development OTP provider. The deterministic fake provider is test-only. Do not enable auth with guessed credentials or expect a local OTP to be printed. No paid SMS credentials are included in this repository.

Recording routes are mounted only when auth, PostgreSQL and S3-compatible storage are all configured. A successful upload means the final object was durably stored, integrity-verified and committed with PostgreSQL metadata. It does **not** mean speech processing succeeded.

## Current recording limits and contract notes

Defaults: 512 MiB per recording, 8 MiB per part, 64 parts, at most 3 open sessions per device, at most 2 concurrent part writes per session, 24-hour session lifetime, 90-day retention and a 4-hour declared-duration cap. All limits are server-configured.

`duration_ms` is a client-declared hint capped by configuration. Ghif does not independently parse media to verify duration. Audio/container declarations are allowlisted and the initial header bytes are checked; part and full-recording SHA-256 values are verified against durable object metadata.

## Known unimplemented capabilities

- Durable processing jobs, outbox, worker leases/retries and VoxPipe HTTP adapter (#19).
- Runtime local fake OTP provider; current auth enablement requires owner-configured Kavenegar.
- Playback/download or media streaming API.
- Audio duration parsing/independent media validation.
- Account deletion and user-configurable retention overrides.
- Stable Remote Vault v1 contract, mobile integration requirement or public compatibility promise.
- Object-store List/multipart support; cleanup inventory is PostgreSQL-backed.
- Dashboard, Kubernetes, microservices, mandatory cloud services or paid model execution.

## Roadmap and architecture

- [Delivery roadmap](docs/ROADMAP.md)
- [Local development](docs/LOCAL_DEVELOPMENT.md)
- [Recording ingestion design](docs/design/RECORDING_INGESTION_DESIGN.md)
- [Processing adapter design](docs/design/PROCESSING_ADAPTER_DESIGN.md)
- [Provisional Remote Vault draft](docs/contracts/REMOTE_VAULT_V1_DRAFT.md)
- [Issue #18 — recording ingestion](https://github.com/mojtaba-arvin/ghif/issues/18)
- [Issue #19 — durable processing and VoxPipe adapter](https://github.com/mojtaba-arvin/ghif/issues/19)

## Contributing

- [Contributor guide](CONTRIBUTING.md)
- [Branch naming policy](docs/governance/branch-naming.md)
- [Commit message policy](docs/governance/commit-messages.md)

## License

MIT. No license change is authorized or implied.
