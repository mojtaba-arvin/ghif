# Ghif

## Final verified repository snapshot — 2026-12-26 (audit baseline before PR #523)

The audit baseline is protected `main` at `b71fdaa30412bf0d91060aea73b379dd92a482bb`, the merge commit for PR #522. This PR (#523) reconciles the documentation-only drift discovered after that baseline; its own merge commit is recorded by the PR and is not represented as a pre-existing source SHA.

- **Branches and PRs:** the pre-PR #523 inventory contained only protected `main` and zero open PRs. PR #522 is merged; the superseded feature branch was deleted through Gateway GH-005 [#16745](https://github.com/mojtaba-arvin/github-agent-gateway/issues/16745), with exact-ref readback returning 404 and all six useful paths preserved on `main`.
- **Open Issues:** 11 total after #523 is completed: 10 project/acceptance Issues (#1, #68, #91, #99, #109, #192, #193, #194, #306 and #310) plus workflow-owned #287. #91 remains `status:deferred`; #287 is a workflow-maintained read model and must never be edited manually.
- **Pending-work index:** latest observed refresh [#51875403409](https://github.com/mojtaba-arvin/ghif/actions/runs/51875403409) passed on audit SHA `b71fdaa30412bf0d91060aea73b379dd92a482bb`; it ran before Issue #523 and this branch were created. The post-merge refresh must be read back after #523 closes. #287 remains read-only to agents.
- **Exact-current-main Remote Vault conformance:** [run #51874794823](https://github.com/mojtaba-arvin/ghif/actions/runs/51874794823) completed successfully on exact source SHA `b71fdaa30412bf0d91060aea73b379dd92a482bb`. The workflow checked out immutable Remote Vault Contract commit `f9fc659463fcb74f7b961c25001e2af9cd2acf93` (draft.7), including upstream PRs #180 and #181. This is disposable PostgreSQL/MinIO adapter evidence, not stable-v1 approval or production acceptance.
- **Exact PR #521 checks:** [policy #51872922177](https://github.com/mojtaba-arvin/ghif/actions/runs/51872922177), [identity #51872922202](https://github.com/mojtaba-arvin/ghif/actions/runs/51872922202), [live Kotlin/Swift #51872922170](https://github.com/mojtaba-arvin/ghif/actions/runs/51872922170), [receipt/cursor #51872922263](https://github.com/mojtaba-arvin/ghif/actions/runs/51872922263) and [Local Product E2E #51872922220](https://github.com/mojtaba-arvin/ghif/actions/runs/51872922220) passed. Local Product E2E uploaded sanitized artifact `ghif-local-voxpipe-acceptance` (ID `17882322414`) and cleaned up disposable resources.
- **Remaining acceptance:** shared Remote Vault contract/consumer acceptance (#99/#109); independent identity trust-profile and rollout acceptance (#192); production key custody, external alert receiver/incident drill and deployed edge-proxy redaction (#193); independent durability/production RPO/RTO and provider/backup evidence (#194/#68); and downstream native iOS Simulator acceptance (#306/#310). Optional credentialed provider dispatch #91 remains deferred. No stable-v1, production, provider-erasure, off-host backup-expiry or native iOS acceptance claim is made.

See [the delivery roadmap](docs/ROADMAP.md) for dependency order and evidence boundaries.

## Local GHif + VoxPipe product composition

For the integrated product path, use the [local product quickstart](docs/operations/local-product-quickstart.md). It starts GHif and VoxPipe with independent databases, storage and worker processes, provisions a disposable local account/device and runs a real local Faster-Whisper E2E. Android and iOS remain native clients and connect only to GHif; they are not Docker services. Remote Vault and credentialed external-provider acceptance #91 are not prerequisites.

From a workspace with sibling `ghif/` and `voxpipe/` checkouts:

```sh
python3 scripts/product_dev.py up
python3 scripts/product_dev.py e2e
python3 scripts/product_dev.py down
```

Use `python3 scripts/product_dev.py reset` only when you intend to delete this product stack's local databases, media and model cache.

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

For production authenticated deployments, the owner supplies independent OTP/refresh-token peppers, an Ed25519 signing key, issuer/audience values and an approved OTP provider such as Kavenegar; these credentials are never committed. The disposable local product stack is separate: `python3 scripts/product_dev.py up` generates short-lived local secrets and uses the local tmpfs OTP sink, so it requires no SMS credentials, production account, cloud service or permanent secret. CI uses deterministic fake delivery for unit tests and a real local OTP flow for the Compose product E2E; it does not send SMS.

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
- [Release policy and immutable image references](docs/operations/RELEASE_POLICY.md)
- [Restore reconciliation runbook](docs/operations/RESTORE_RECONCILIATION.md)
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
- [Issue #174 — mobile auth/device API](https://github.com/mojtaba-arvin/ghif/issues/174)
- [Issue #175 — privacy-safe mobile telemetry and KPI](https://github.com/mojtaba-arvin/ghif/issues/175)
- [Issue #194 — durability and recovery acceptance](https://github.com/mojtaba-arvin/ghif/issues/194)
- [Issue #208 — shared mobile brand profile](https://github.com/mojtaba-arvin/ghif/issues/208)

## Governance and license

The repository remains MIT. Issue #3 is an owner decision; no license change is implied. The Remote Vault contract is maintained independently and remains optional.

- [Branch naming policy](docs/governance/branch-naming.md)
- [Commit message policy](docs/governance/commit-messages.md)

Kubernetes, microservices, mandatory cloud services, paid model execution and a dashboard are not part of this implementation phase.
