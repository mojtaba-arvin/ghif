# Ghif

## Live repository snapshot — 2026-12-23 (post-PR #469)

The protected-main SHA at this snapshot is `d3b3015ee10a0e69b6e9a1b46a75d39d7289c9f9`. The runtime implementation baseline was merged in PR #462 at `a455bfb2ed4ada9005e3d9d13c75aafdacae401b`; the documentation-only follow-up PR #467 merged at `25deb8988c41e1f19bb180ad383f38418892f234`; and the CI-only durability summary fix PR #469 merged at the current snapshot SHA. The two follow-ups do not change product runtime behavior.

- **CRY:** exact-main [run #51306756664](https://github.com/mojtaba-arvin/ghif/actions/runs/51306756664) passed CRY-001..016: 16 PASS, 0 FAIL, 0 SKIP. CRY-008 operator key-custody/compromise/retirement/alert drills and CRY-016 deployed edge-proxy/load-balancer redaction remain external acceptance.
- **Identity:** exact-main [run #51307611960](https://github.com/mojtaba-arvin/ghif/actions/runs/51307611960) passed the IDN-001..014 Go integration workflow using pinned PostgreSQL and the immutable Remote Vault Contract. Independent contract #18 trust-profile acceptance and measured rollout/revocation/compromise bounds remain open. Kotlin/Swift live adapter baseline passed in [run #51301065119](https://github.com/mojtaba-arvin/ghif/actions/runs/51301065119).
- **Durability:** the exact-main run [#51304182342](https://github.com/mojtaba-arvin/ghif/actions/runs/51304182342) passed DUR-001..015 (15 PASS, 0 FAIL, 0 SKIP) on the pre-fix baseline, but its Markdown summary had a shell backtick warning. PR #469 fixes this and its exact-head rerun [#51305069198](https://github.com/mojtaba-arvin/ghif/actions/runs/51305069198) passed 15/15 with all provenance lines rendered literally and no command-not-found warnings. The post-merge exact-main rerun [#51308155662](https://github.com/mojtaba-arvin/ghif/actions/runs/51308155662) completed successfully: 15 PASS, 0 FAIL, 0 SKIP; contract profile, PostgreSQL and MinIO provenance lines are present literally and no command-not-found warnings remain. Issue #468 is closed.
- **Distribution:** exact-main API/worker GHCR publication [#51306807224](https://github.com/mojtaba-arvin/ghif/actions/runs/51306807224) passed for source SHA `d3b3015ee10a0e69b6e9a1b46a75d39d7289c9f9`, with provenance attestations signed via Sigstore and uploaded to Rekor and GitHub/GHCR. API digest: `sha256:c1af6df0449b3042227d3ce327e8ae4ecddfb51a2ffa58c9847471f8b96bb7e5`; Worker digest: `sha256:a107ea01ab11dde448267539c1d9253c9470af3842a401f6b416827b8259c1a4`. These are immutable image snapshots, not a SemVer release or production deployment.
- **Repository lifecycle:** exact-main pending-work index refresh [#51306807115](https://github.com/mojtaba-arvin/ghif/actions/runs/51306807115) passed. The live GHif branch inventory contains only protected `main`; no PR is open. The superseded documentation branch was deleted by Gateway GH-005 [#13187](https://github.com/mojtaba-arvin/github-agent-gateway/issues/13187), with post-delete 404 and changed-path preservation verified. Issue #287 remains the machine-maintained pending-work index.
- **Open project acceptance:** #1, #68, #91, #99, #109, #192, #193, #194, #306, #310, #433 and #468 remain open; #465 is closed after PR #467 merged. #68/#91 need provider/operator evidence; #99/#109 and #192/#193/#194 retain independent Remote Vault contract/security/durability acceptance. Do not claim stable Remote Vault v1, provider erasure, off-host backup expiry, production RPO/RTO or production alert delivery.
- **Native iOS acceptance:** iOS PR #315 remains at exact head `4b4d3d230bc966164e375d1b299d7fbbfacd1403`; iOS protected main was last read at `fdd9bd481dcd7395b47bea36ff2f5b38b39fcca7` (62 commits ahead, 8 behind, merge base `899514075123acedf1e6ed32540853b5ccf30e70`). Gateway GH-022 [#13174](https://github.com/mojtaba-arvin/github-agent-gateway/issues/13174) verified `Actions:write` and `Contents:read` for the iOS installation. Gateway GH-020 [#13170](https://github.com/mojtaba-arvin/github-agent-gateway/issues/13170) reached the installation but GitHub returned HTTP 422 for real conflicts in four files: `.github/workflows/release-preflight.yml`, `scripts/tests/test_release_preflight_matrix_gates.py`, `scripts/tests/test_validate_repo_policy.py` and `scripts/validate_repo_policy.py`. A read-only reconciliation window applies until 10:57 UTC; no target writes or replay are attempted before it expires. Exact-head Product E2E/Release Preflight and independent human review #313 remain required.
- **Release boundary:** no GitHub Release, product SemVer version, production deployment, provider-side deletion, off-host backup expiry, App Store/Play publication or production RPO/RTO is implied by these CI results.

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
- Versioned mobile auth/device API v1.0.0 is complete (#174): backend route/schema validation and Android/iOS stable consumer pins are merged. Identity remains disabled by default; production SMS credentials and activation are operator-managed, not implementation acceptance.
- Privacy-minimized mobile telemetry v1.0.0 is complete (#175): authenticated ingestion, idempotency, retention, account-deletion purge, KPI projections, operator-protected reporting, bounded Android/iOS queues and exact-version consumer conformance are merged. Production activation remains opt-in and isolated from recording/import; store installs and provider-receipted APNs/FCM delivery remain separate authoritative sources.
- `ghif.brand-profile/v1` schema, immutable ZIP digest semantics, safe archive validation and publication-readiness checks. Android consumes the profile/archive with synthetic CI evidence (#208).

These are implementation and CI results, not claims of production deployment, external provider acceptance, mobile-store publication or production certification.

## Outstanding acceptance gates

The canonical, continuously reconciled task list and evidence are in [the delivery roadmap](docs/ROADMAP.md). The principal remaining gates are:

- **Native product acceptance (#306/#310/#376/#383):** the real GHif + local VoxPipe backend E2E is green in run #50239571681, and immutable GHif API/worker image support is merged in PR #377. The remaining gate is the exact-source native iOS flow (OTP, upload, transcript, app restart, sanitized evidence); a BuildKit cache-export timeout before Compose startup is not evidence of an OTP/database failure.
- **Mobile brand profile (#208):** the schema, archive integrity contract, and Android/iOS consumer implementations are complete. Branded production packaging still requires owner-approved application/bundle identifiers, App Group/Keychain/background identifiers, display name/palette, real logo/icon assets, and immutable platform archives. No production identity values or placeholder assets are invented.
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
