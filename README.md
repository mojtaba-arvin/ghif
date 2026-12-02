# Ghif

**Status:** initial Go HTTP foundation implemented; database-backed product capabilities are not yet implemented.

Ghif is the product backend/control plane for identity, devices, recording lifecycle, remote ingestion/storage, processing orchestration and dashboard APIs.

## Product boundary

- Android and iOS remain independent open-source apps/SDKs with local-first behavior.
- Mobile clients integrate through a provider-neutral, independently versioned **Remote Vault Contract**; they must not depend on Ghif internal routes, Go packages or database models.
- Ghif implements the server side of that contract.
- VoxPipe remains an independent audio-intelligence engine called through a provider-neutral adapter; it has no Ghif dependency.

## Current implementation

The first Go foundation increment provides:
- A standard-library Go HTTP API entry point.
- Environment-backed configuration and JSON structured logging.
- `GET /healthz` liveness and `GET /readyz` readiness endpoints.
- Bounded HTTP header/idle timeouts and graceful SIGINT/SIGTERM shutdown.
- Unit and HTTP lifecycle tests, plus Go formatting, race-test and vet checks in pull-request CI.

It does **not** yet include PostgreSQL, migrations, MinIO, identity/OTP, devices, recordings, ingestion, processing jobs or Remote Vault v1 compatibility.

## Run locally

Requires Go 1.24 or newer.

```sh
go run ./cmd/ghif
```

The service listens on `:8080` by default. Verify it:

```sh
curl -i http://localhost:8080/healthz
curl -i http://localhost:8080/readyz
```

Configuration:
- `GHIF_HTTP_ADDR` (default `:8080`)
- `GHIF_SHUTDOWN_TIMEOUT` (default `10s`)
- `GHIF_LOG_LEVEL` (`debug`, `info`, `warn`, `error`; default `info`)

Development checks:

```sh
make check
```

## Proposed MVP stack

- Go modular monolith (not premature microservices).
- PostgreSQL for identity, devices, recording metadata, jobs, audit and retention.
- MinIO/S3-compatible object storage behind an adapter.
- Docker Compose for local development.
- OTP provider interface (Kavenegar is a candidate, not a fixed dependency), short-lived access JWT and rotating/revocable refresh sessions.
- Durable ingestion and processing jobs, with SHA-256 integrity, idempotency, resumable upload and deletion propagation.

## Roadmap and architecture

- [Delivery roadmap](docs/ROADMAP.md)
- [Proposed architecture](docs/ARCHITECTURE.md)
- [Provisional Remote Vault Contract draft](docs/contracts/REMOTE_VAULT_V1_DRAFT.md)
- [Issue #1 — project foundation](https://github.com/mojtaba-arvin/ghif/issues/1)
- [Issue #2 — independent contract repository](https://github.com/mojtaba-arvin/ghif/issues/2)
- [Issue #3 — license decision](https://github.com/mojtaba-arvin/ghif/issues/3)
- [Issue #13 — Go HTTP foundation](https://github.com/mojtaba-arvin/ghif/issues/13)

## Contributing and repository policy

- [Contributor guide](CONTRIBUTING.md)
- [Branch naming policy](docs/governance/branch-naming.md)
- [Commit message policy](docs/governance/commit-messages.md)

## License

The repository currently contains an MIT LICENSE. A prior planning direction considered Apache-2.0; this is intentionally unresolved and tracked in Issue #3. Do not assume a license change has been approved.

## Non-goals for MVP

Kubernetes, microservices, mandatory cloud services, paid model/API execution, Speech-to-Action and full enterprise multi-tenancy. Keep tenant authorization and data isolation boundaries in the design from the beginning.
