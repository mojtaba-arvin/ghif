# Ghif

**Status:** architecture and repository bootstrap stage. No backend API, database migrations, object storage service, production environment or Remote Vault v1 compatibility is implemented yet.

Ghif is the product backend/control plane for identity, devices, recording lifecycle, remote ingestion/storage, processing orchestration and dashboard APIs.

## Product boundary

- Android and iOS remain independent open-source apps/SDKs with local-first behavior.
- Mobile clients integrate through a provider-neutral, independently versioned **Remote Vault Contract**; they must not depend on Ghif internal routes, Go packages or database models.
- Ghif implements the server side of that contract.
- VoxPipe remains an independent audio-intelligence engine called through a provider-neutral adapter; it has no Ghif dependency.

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

## Contributing and repository policy

- [Contributor guide](CONTRIBUTING.md)
- [Branch naming policy](docs/governance/branch-naming.md)
- [Commit message policy](docs/governance/commit-messages.md)

## License

The repository currently contains an MIT LICENSE. A prior planning direction considered Apache-2.0; this is intentionally unresolved and tracked in Issue #3. Do not assume a license change has been approved.

## Non-goals for MVP

Kubernetes, microservices, mandatory cloud services, paid model/API execution, Speech-to-Action and full enterprise multi-tenancy. Keep tenant authorization and data isolation boundaries in the design from the beginning.
