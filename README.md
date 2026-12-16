# Ghif

Ghif is a self-hostable Go modular-monolith backend/control plane. It owns identity, devices, recording metadata and lifecycle, object-storage coordination and optional durable processing orchestration.

Android and iOS remain independent clients. VoxPipe remains an independently deployable audio-processing engine; Ghif will integrate with it only through its documented versioned public Consumer API. No mobile implementation details or Ghif account/device business logic belong in VoxPipe.

## Current implementation status

Merged on protected `main`:

- Go modular-monolith HTTP API, structured logging, health/readiness endpoints and graceful shutdown.
- PostgreSQL connection pooling, ordered migrations and MinIO/S3-compatible object storage.
- Phone identity, OTP challenges, sessions/refresh-token rotation and device registry.
- Authenticated, bounded, resumable recording uploads, SHA-256 verification, lifecycle state and cleanup ledger (#18).
- Independent RIFF/WAVE PCM validation, verified media metadata and authenticated owner/device-scoped streaming retrieval (#34/#35).
- Durable processing jobs/outbox, lease-fenced worker, storage-backed verified media and atomic enqueue; tenant-scoped VoxPipe OIDC and optional worker runtime (#19, #45, #67).
- Receipt-based account deletion, immediate session/device revocation, retention holds and truthful `provider_pending` / `retention_exception` states (#46/#68).
- Signed append-only deletion tombstone register, verification CLI, restore-time reconciliation/apply, signed receipt, API/worker startup fence and disposable PostgreSQL/MinIO restore drill (#88/#194). The drill proves local recovery behavior, not production RPO/RTO or provider-side erasure.
- First-party identity authorization matrix for Remote Vault's configured-key-set deployment (#192): PR #276 adds bearer-claim, scope, session-revocation and subject/device-isolation coverage; PR #278 adds missing-kid, HS256, alg=none and duplicate Authorization-header rejection. PostgreSQL-backed Go/race/Compose tests passed in #49142399048; live Kotlin/Swift adapter conformance passed 50/50 each against four disposable identities in #49140356365 and #49142399039. Production trust-profile acceptance remains open.
- Non-root API/worker images, default local Compose stack, multi-architecture `linux/amd64` and `linux/arm64` GHCR publication, SBOM, provenance and GitHub attestations (#71).
- Versioned mobile auth/device API with route-to-handler validation, deterministic fixtures and HTTP coverage for OTP, refresh, sessions, devices and account deletion (#174). Stable `1.0.0` is published in PR #291 at immutable contract source commit `bd7773158754db477eca896da1f47b0eb8ffbf02`; Android's stable fixture pin is merged in Android PR #294 and iOS's package pin is pending PR #285. Android adapter/fixtures (#264/#271) and iOS adapter (#278) are merged. Identity remains disabled by default; no production SMS readiness is implied.
- Privacy-minimized mobile telemetry contract, authenticated device-bound ingestion, idempotency, rate limits, raw-event retention, account-deletion purge, account-linked KPI projections and operator-protected aggregate reporting (#175). Android's bounded queue/batch sender is merged (Android PR #280); iOS's authenticated batch sender is merged (iOS PR #281). Both remain optional/manual and isolated from recording/import. Stable telemetry `1.0.0` candidate is in Draft PR #295, rebuilt from current `main`; protected `main` remains on `1.0.0-draft.1`. Do not promote until Android Ghif-only consent/account settings and lifecycle wiring, iOS exact-version consumer conformance, both consumer checks and deployment configuration pass. Stable client pins follow publication. Failure-injection tests prove a telemetry-ingestion outage does not block recording upload-session creation.
- `ghif.brand-profile/v1` schema, immutable ZIP digest semantics, safe archive validation and publication-readiness checks. Android consumes the profile/archive with synthetic CI evidence (#208).

These are implementation and CI results, not claims of production deployment, external provider acceptance, mobile-store publication or production certification.

## Outstanding acceptance gates

The canonical, continuously reconciled task list and evidence are in [the delivery roadmap](docs/ROADMAP.md). The principal remaining gates are:

- **Mobile brand profile (#208):** profile revision `2026.12.1`, the selected identity and both immutable platform archives are published in Ghif commit `4eb74d58a70a7996153b8bffe8316c5f9430c0a7`. Android PR #324 and iOS PR #294 are merged; the real profile-driven Android debug build and iOS simulator build passed, as did Android's native local product E2E and both iOS simulator XCTest suites. Google Play / Apple Developer identifier registration, signing and store submission remain separate release-owner gates.
- **Mobile auth/device API (#174):** stable v1 promotion candidate is in Draft PR #269; the published OpenAPI contract remains `1.0.0-draft.1` until Android/iOS consumer acceptance passes. iOS adapter implementation is still outstanding; no production SMS readiness is implied.
- **Mobile telemetry (#175):** stable v1 `1.0.0` candidate is in Draft PR #295, rebuilt from current `main` rather than the superseded stacked #273 branch. Android PR #280 and iOS PR #281 provide bounded queues/authenticated batch senders with draft-contract consumer tests; Android lifecycle/consent and iOS exact-version conformance remain promotion gates. Store installs and provider-receipted APNs/FCM delivery remain separate authoritative sources; telemetry stays optional and must never gate recording.
- **Provider retention/deletion (#68):** obtain verifiable provider erasure receipts, historical/off-host backup expiry and legal-hold evidence. Local deletion, cancellation or provider retention opt-out is not a deletion receipt.
- **Real provider acceptance (#91):** run the synthetic-WAV dispatch/retrieval/restart/revocation smoke against an operator-controlled deployment with owner-managed credentials and a dedicated test tenant. No deployment or paid provider call is fabricated.
- **Optional Remote Vault contract (#99/#109):** finish the pinned draft's live conformance, cursor/deletion lifecycle and security acceptance. Identity (#192) now has merged authorization/algorithm-rejection matrices (#276/#278) and passing disposable Kotlin/Swift adapter runs, but independent trust-profile and production acceptance remain open. The DUR-001..015 crash/restart matrix passed on disposable PostgreSQL+MinIO in #49142399048; production storage guarantees, RPO/RTO and independent Contract #19 acceptance remain open. Receipt security (#193) is a separate gate. The public contract is still a draft, not stable v1. This optional adapter must not block the self-hosted core.
- **Production operations (#194):** the DUR-001..015 crash/restart matrix is now executed on the disposable PostgreSQL+MinIO profile in #49142399048 with exact source/tree, contract pin and image digests recorded in Remote Vault Contract #19. Remaining work is independent Contract #19 acceptance, production storage guarantees and measured RPO/RTO, provider erasure and off-host backup-expiry evidence. Live Kotlin/Swift adapter runs #49140356365 and #49142399039 are separate adapter coverage, not production operational proof.

Identity, telemetry, push and Remote Vault remain independently optional. None may gate offline/local recording, playback, export or deletion.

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
