# Ghif

## Live repository snapshot — 2026-12-26 (post-PR #506)

Protected `main` is at `5e82404f5ece864d9e1850f9721d0fecc5977792`. PR [#506](https://github.com/mojtaba-arvin/ghif/pull/506) merged the live Kotlin/Swift CRY adapter coverage. Exact-head policy [#51849192435](https://github.com/mojtaba-arvin/ghif/actions/runs/51849192435), live adapter [#51848766828](https://github.com/mojtaba-arvin/ghif/actions/runs/51848766828), receipt/cursor [#51848766787](https://github.com/mojtaba-arvin/ghif/actions/runs/51848766787), and identity [#51848766782](https://github.com/mojtaba-arvin/ghif/actions/runs/51848766782) checks passed.

- **Pull requests:** PR #506 is merged; the open-PR inventory was empty after merge. Its replacement head branch was auto-deleted.
- **Branches:** the superseded source branch `test/issue-193-cry-live-adapter-vectors` contains only the two exact file contents preserved by PR #506. Gateway GH-005 retirement request [#16618](https://github.com/mojtaba-arvin/github-agent-gateway/issues/16618) was submitted with exact ref and default-branch SHA guards. Do not call cleanup complete until Gateway reports success and a fresh lookup confirms the ref is absent.
- **Issues:** #193 remains open only for independent operational/security acceptance; #433/#306/#310 remain open for native iOS acceptance; #99/#109, #192, #194, #68 and #91 retain their separate contract, production, provider or operator gates. #287 is the workflow-owned pending-work index and must not be edited manually.
- **CRY evidence:** Go CRY-001..016 passed 16/16 with zero failures/skips on protected main [#51845614627](https://github.com/mojtaba-arvin/ghif/actions/runs/51845614627). Kotlin and Swift live adapters passed client-applicable CRY-002/003/004/005/006/009/011/012/014/015 plus CRY-016 application-log canary checks [#51848766828](https://github.com/mojtaba-arvin/ghif/actions/runs/51848766828). This is not stable-v1 or production acceptance.
- **Pending-work automation:** post-merge refresh [#51853664694](https://github.com/mojtaba-arvin/ghif/actions/runs/51853664694) passed. The index remains workflow-owned and read-only.
- **Release boundary:** GHCR image publication is separate from product release; no SemVer release, GitHub Release, provider dispatch or production deployment is claimed.

See [the delivery roadmap](docs/ROADMAP.md) for the dependency-ordered backlog and acceptance boundaries.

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
