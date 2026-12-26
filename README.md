# Ghif

## Final verified repository snapshot — 2026-12-26 (post-PR #529 and current image publish)

Protected `main` is `c760a82edcdefe3d987cf49c8f54d68e1960cfc6`. The last runtime-code baseline is `338e923a25a8cacd281a23bb6708964d921cbede`; the only commits after that baseline (#526, #528 and #529) changed documentation only. Current API/worker images were republished from the exact current protected-main SHA in [GHif publish run #51929525039](https://github.com/mojtaba-arvin/ghif/actions/runs/51929525039).

- **Published API image:** `ghcr.io/mojtaba-arvin/ghif-api@sha256:985d88a212e432cc6c030e6bd7e8191c24f32dd3ef3ed06ff5d7ecb1e4018ca1`.
- **Published Worker image:** `ghcr.io/mojtaba-arvin/ghif-worker@sha256:361a12812d600bf284ae41cb5157622045f8be5c449e4cb7e9e6d39a2ffc4d95`.
- **Image evidence:** both manifests target `linux/amd64` and `linux/arm64`; SBOM, BuildKit provenance and GitHub build-provenance attestations succeeded. Both OCI revision labels identify `c760a82edcdefe3d987cf49c8f54d68e1960cfc6`.
- **Repository inventory:** immediately before this documentation reconciliation branch, protected `main` was the only branch and there were zero open PRs. The temporary branch for this docs-only reconciliation will be removed after its PR merges.
- **Open Issues:** 10 total — 9 project/acceptance Issues (#1, #68, #91, #99, #192, #193, #194, #306 and #310) plus workflow-owned #287. #91 remains `status:deferred`; #109 and #525 are closed as completed; #287 is a workflow-maintained read model and must never be edited manually.
- **Pending-work index:** the last verified refresh before this documentation branch, [#51915901702](https://github.com/mojtaba-arvin/ghif/actions/runs/51915901702), passed on exact main SHA `c760a82edcdefe3d987cf49c8f54d68e1960cfc6`. Read-back confirmed `active_issues=[]`, `open_pull_requests=[]` and `unlinked_branches=[]`. A post-merge refresh will verify this docs branch is retired.
- **Exact runtime-baseline Remote Vault live conformance:** [run #51904531503](https://github.com/mojtaba-arvin/ghif/actions/runs/51904531503) passed on runtime source SHA `338e923a25a8cacd281a23bb6708964d921cbede`, using immutable Remote Vault Contract draft.7 pin `f9fc659463fcb74f7b961c25001e2af9cd2acf93`. Both Kotlin and Swift adapters passed all 50 client-applicable cases, including PAGE-001/002, DEL-001/002, ERR-001 request-ID/error-envelope assertions, and the CRY-016 application-log canary. This is disposable PostgreSQL/MinIO evidence, not stable-v1 or production acceptance.
- **Exact runtime-baseline security matrices:** Identity [#51904356811](https://github.com/mojtaba-arvin/ghif/actions/runs/51904356811) passed IDN-001..014; durability [#51904317620](https://github.com/mojtaba-arvin/ghif/actions/runs/51904317620) passed DUR-001..015 (15 PASS, 0 FAIL, 0 SKIP); receipt/cursor [#51904440405](https://github.com/mojtaba-arvin/ghif/actions/runs/51904440405) passed CRY-001..016 (16 PASS, 0 FAIL, 0 SKIP). All three ran on runtime source SHA `338e923a25a8cacd281a23bb6708964d921cbede`.
- **Remaining acceptance:** independent Remote Vault contract/consumer acceptance (#99); identity trust-profile and production rollout/revocation evidence (#192); production key custody, external alert receiver/incident drill and deployed edge-proxy redaction (#193); production RPO/RTO, off-host backup expiry and provider evidence (#194/#68); and downstream native iOS Simulator acceptance (#306/#310). Optional credentialed provider dispatch #91 remains deferred. No stable-v1, production, provider-erasure, off-host backup-expiry or native iOS acceptance claim is made.
- **Native iOS status:** downstream acceptance remains open under #306/#310. iOS [PR #363](https://github.com/mojtaba-arvin/ios-sim-call-recorder/pull/363), head `7c7d2b73064109fc2617fd5a9e9542cf8adde013`, is stacked on parent PR #354. It repairs Xcode-valid Simulator destination selection and pins GHif source plus both OCI images to the current source revision `c760a82edcdefe3d987cf49c8f54d68e1960cfc6`. Product E2E request [Gateway #17184](https://github.com/mojtaba-arvin/github-agent-gateway/issues/17184) is admitted and queued; Release Preflight request [#17185](https://github.com/mojtaba-arvin/github-agent-gateway/issues/17185) is awaiting queue admission. Earlier runs on stale source/image pins are not acceptance evidence. Keep #306/#310 open until the exact-head native OTP/upload/transcript/restart assertions, sanitized evidence upload/cleanup and separate human security review #313 pass.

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
