# GHif

GHif is a self-hostable backend for secure audio recording, upload, processing orchestration and transcript delivery. It is a Go modular monolith: one API service and an optional worker, backed by PostgreSQL and S3-compatible object storage. VoxPipe is a separate audio-processing engine; mobile clients communicate with GHif, never directly with VoxPipe.

> **Current delivery boundary:** the local GHif + VoxPipe Docker product path is implemented and has real local Faster-Whisper end-to-end coverage. This is not a claim of production deployment, real SMS delivery, external-provider acceptance, production recovery certification, or completed native iOS acceptance. See [current roadmap](docs/ROADMAP.md).

## Start here

Choose the path that matches what you want to run:

| Goal | Start with | What it runs |
|---|---|---|
| Try the complete local product, including real local transcription | [GHif + VoxPipe quickstart](docs/operations/local-product-quickstart.md) | GHif API/worker, VoxPipe API/workers, two PostgreSQL databases, MinIO and a local speech model |
| Run GHif infrastructure/API alone | [Local development](docs/LOCAL_DEVELOPMENT.md) | GHif API, PostgreSQL and MinIO; auth and processing are disabled by default |
| Deploy pinned GHif container images | [Container deployment guide](docs/CONTAINERS.md) and [deployment checklist](docs/operations/DEPLOYMENT_GUIDE.md) | API and optional worker images; operator-managed production infrastructure and secrets |
| Integrate an Android/iOS client | [Mobile API contract](docs/contracts/MOBILE_CLIENT_API_V1.yaml) | Versioned GHif HTTP API and schemas |

## Full local product: GHif + VoxPipe

This is the recommended path when you want to see recording upload, processing and transcript retrieval working together.

**Prerequisites**
- Docker Engine/Desktop with Compose v2.24.4 or newer.
- Python 3.11+ and Git.
- Two sibling checkouts named `ghif` and `voxpipe`.
- Internet access for the first image/model downloads and enough disk, memory and CPU for local inference.

Expected layout:

```text
workspace/
  ghif/
  voxpipe/
```

From `workspace/ghif`:

```sh
python3 scripts/product_dev.py up
python3 scripts/product_dev.py status
python3 scripts/product_dev.py e2e
```

The bootstrap creates a private, ignored `.env.product.local` file with ephemeral secrets, starts both services and provisions a disposable local account/device. The E2E command sends a synthetic WAV through GHif, the real local VoxPipe Consumer API and the pinned local Faster-Whisper model, then checks the GHif-owned transcript result and recovery/isolation behavior. No SMS, hosted STT provider or production credentials are used.

Useful commands:

```sh
python3 scripts/product_dev.py logs
python3 scripts/product_dev.py mobile
python3 scripts/product_dev.py down
# Destructive: removes this product stack's databases, media, model cache and local secrets.
python3 scripts/product_dev.py reset
```

Only GHif is exposed to the host, on `127.0.0.1:8080`. Android Emulator uses `http://10.0.2.2:8080`; iOS Simulator uses `http://127.0.0.1:8080`. Physical devices are not exposed by the default stack. Full instructions, OTP retrieval, native-client commands, topology and troubleshooting are in the [local product quickstart](docs/operations/local-product-quickstart.md).

## GHif standalone

For API and infrastructure development without VoxPipe:

```sh
cp .env.example .env
docker compose up -d --build
curl --fail http://localhost:8080/healthz
curl --fail http://localhost:8080/readyz
```

The default standalone stack starts GHif API, PostgreSQL and MinIO. Authentication is disabled by default, so identity, device, recording and authenticated result routes are not mounted. Processing is also disabled. To enable authenticated recording locally, configure the required local identity secrets and an explicitly supported OTP provider; see [Local development](docs/LOCAL_DEVELOPMENT.md). Do not use the example credentials outside an isolated local environment.

## API and contracts

- **Mobile API:** [OpenAPI 3.1 contract](docs/contracts/MOBILE_CLIENT_API_V1.yaml). It describes paths, methods, request/response schemas, security requirements and error responses. Import it into [Swagger Editor](https://editor.swagger.io/) or Postman to inspect and exercise the contract.
- **Processing result:** [Processing result API](docs/design/PROCESSING_RESULT_API.md).
- **Processing status:** [Processing status API](docs/design/PROCESSING_STATUS_API.md).
- **Recording upload:** [Recording ingestion design](docs/design/RECORDING_INGESTION_DESIGN.md).
- **Media delivery:** [Media delivery contract](docs/design/MEDIA_DELIVERY_CONTRACT.md).
- **Telemetry:** [OpenAPI contract](docs/contracts/MOBILE_TELEMETRY_V1.yaml) and [event schema](docs/contracts/MOBILE_TELEMETRY_EVENT_V1.schema.json).
- **Health:** `GET /healthz` is process liveness; `GET /readyz` checks configured dependencies. Optional routes are mounted only when their corresponding features and dependencies are enabled.

The OpenAPI mobile contract is the client-facing contract; it does not claim to describe every internal, operator-only or conditionally mounted endpoint. The deployed server configuration determines which optional routes are available.

## Architecture and data ownership

- GHif owns users, sessions, devices, recording metadata, original media lifecycle, processing jobs, stored transcript results, access controls and deletion orchestration.
- VoxPipe owns its independent ingestion/workflow/model runtime and provider-specific processing state.
- PostgreSQL stores metadata and durable job state. MinIO is the local Compose S3-compatible default; another S3-compatible store can be configured at the application layer.
- API and worker are separate processes from the same Go source. The worker calls the versioned VoxPipe Consumer API using a scoped service identity. End-user JWTs are not forwarded.
- The system is a modular monolith, not a collection of GHif microservices. A dashboard, Kubernetes requirement and mandatory hosted control plane are out of scope.

See [Architecture](docs/ARCHITECTURE.md) for boundaries and [Roadmap](docs/ROADMAP.md) for current delivery/acceptance state.

## Production deployment: read before deploying

Published images are available in GHCR for `linux/amd64` and `linux/arm64`. Deploy by immutable digest, not by the moving `main` tag:

- `ghcr.io/mojtaba-arvin/ghif-api@sha256:<digest>`
- `ghcr.io/mojtaba-arvin/ghif-worker@sha256:<digest>`

The [production Compose override](compose.production.yaml) pins GHif images and selects production runtime/auth settings. It is an image/runtime override, **not a complete turnkey production platform**: operators must provide and secure the database, object storage, TLS/ingress, backup/restore, monitoring, identity keys, JWKS issuer and OTP delivery configuration. The base Compose topology includes local PostgreSQL and MinIO services; review and adapt infrastructure endpoints and persistence for the target environment before production use.

Production auth requires an HTTPS JWKS URL, issuer/audience, independent OTP and refresh peppers, an Ed25519 signing key/key ID, and Kavenegar API key/template (unless a different supported provider is implemented). Local OTP is rejected outside local runtime. Never commit credentials or use example values in production. Follow the [deployment checklist](docs/operations/DEPLOYMENT_GUIDE.md), [container guide](docs/CONTAINERS.md), [backup/restore runbook](docs/operations/BACKUP_RESTORE.md), and [restore reconciliation runbook](docs/operations/RESTORE_RECONCILIATION.md).

There is currently no declared SemVer product release or GitHub Release. GHCR publication is a container snapshot channel; see [release policy](docs/operations/RELEASE_POLICY.md).

## Development and validation

Requirements for Go development are Go 1.24+ and Docker for integration tests.

```sh
make fmt-check
go mod verify
go test -race ./...
go vet ./...
```

Pull requests run the repository's path-classified policy checks. Changes to the product Compose topology additionally run Compose contract validation; the local-product bootstrap workflow validates Python bootstrap/E2E tooling. See [CI validation policy](docs/ci-validation-policy.md).

## Documentation map

| Area | Reference |
|---|---|
| System design | [Architecture](docs/ARCHITECTURE.md), [component ownership](docs/architecture/component-ownership.md) |
| Local setup | [Local development](docs/LOCAL_DEVELOPMENT.md), [GHif + VoxPipe quickstart](docs/operations/local-product-quickstart.md) |
| Deployment | [Deployment guide](docs/operations/DEPLOYMENT_GUIDE.md), [containers](docs/CONTAINERS.md), [release policy](docs/operations/RELEASE_POLICY.md) |
| API contracts | [Mobile API OpenAPI](docs/contracts/MOBILE_CLIENT_API_V1.yaml), [telemetry OpenAPI](docs/contracts/MOBILE_TELEMETRY_V1.yaml) |
| Recording and processing | [Upload design](docs/design/RECORDING_INGESTION_DESIGN.md), [orchestration](docs/design/PROCESSING_ORCHESTRATION_DESIGN.md), [worker](docs/design/PROCESSING_WORKER_IMPLEMENTATION.md), [result API](docs/design/PROCESSING_RESULT_API.md) |
| Security and privacy | [Identity/token security](docs/security/IDENTITY_ACCESS_TOKENS.md), [account deletion](docs/operations/ACCOUNT_DELETION.md), [backup/restore](docs/operations/BACKUP_RESTORE.md) |
| Current status | [Roadmap](docs/ROADMAP.md), [open GHif issues](https://github.com/mojtaba-arvin/ghif/issues) |

## License

GHif is licensed under the [MIT License](LICENSE).
