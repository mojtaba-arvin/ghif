# Ghif

## Final verified repository snapshot — 2026-12-26 (post-PR #516)

The protected runtime baseline is `main` at `224795149d0060589a349f6dd71ac70b2dca842d`, the merge commit for PR #516. PRs #506, #508, #510, #514 and #516 are merged. PR #516 adds the durable security-alert outbox, lease-based delivery worker, bounded retries, idempotent event IDs, sanitized HMAC-SHA-256 signed HTTPS webhook delivery, configuration validation and the operator delivery runbook.

- **Branch inventory:** only protected `main`; no non-default branches remain. The PR #516 feature branch was automatically deleted on merge and the exact-ref readback returned HTTP 404. The superseded CRY adapter source ref was deleted through Gateway [#16628](https://github.com/mojtaba-arvin/github-agent-gateway/issues/16628), with HTTP 204 and exact-ref HTTP 404; its changes are preserved by PR #506.
- **Open PR inventory:** zero after this documentation reconciliation PR merges and auto-deletes its branch.
- **Open Issues:** after Issue #517 closes, 11 remain: 10 project/acceptance Issues plus workflow-owned #287. #433 is completed/closed; #91 is explicitly `status:deferred`.
- **Pending-work index:** latest successful pre-documentation refresh [#51869795116](https://github.com/mojtaba-arvin/ghif/actions/runs/51869795116) passed with full branch/issue/PR coverage and `active_issues=[]`, `open_pull_requests=[]`, `unlinked_branches=[]`. #287 is workflow-owned; do not edit it manually. The post-merge refresh is verified in the umbrella Issue #1.
- **PR #516 exact-head evidence:** [Pull request policy #51868996492](https://github.com/mojtaba-arvin/ghif/actions/runs/51868996492) passed full Go/race/integration, backup/restore and tombstone pre-replay fixture, static analysis, Compose E2E, multi-architecture images and runtime profile validation. [Receipt/cursor #51868996505](https://github.com/mojtaba-arvin/ghif/actions/runs/51868996505), [identity #51868996484](https://github.com/mojtaba-arvin/ghif/actions/runs/51868996484), [live Kotlin/Swift adapters #51868996482](https://github.com/mojtaba-arvin/ghif/actions/runs/51868996482), and [Local Product E2E #51868996705](https://github.com/mojtaba-arvin/ghif/actions/runs/51868996705) also passed. Local Product E2E uploaded its evidence artifact and confirmed disposable-resource cleanup.
- **Remaining acceptance:** shared Remote Vault contract/consumer vectors (#99/#109); independent identity trust-profile and rollout acceptance (#192); production key custody, external alert destination/receipt, incident drill and deployed edge-proxy redaction (#193); production durability/RPO/RTO and provider/backup evidence (#194/#68); and downstream native iOS Simulator acceptance (#306/#310). Optional credentialed provider dispatch #91 remains deferred. These are external, cross-repository or production-evidence gates—not known unfinished GHif runtime implementation. No stable-v1 or production-acceptance claim is made.

See [the delivery roadmap](docs/ROADMAP.md) for the dependency-ordered backlog and evidence boundaries.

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
