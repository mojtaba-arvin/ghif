# Ghif

## Live repository snapshot — 2026-12-24 (post-PR #499 and Gateway branch cleanup)

This audit snapshot is anchored to protected `main` at `7485bcfd4175037b669ce3a66e079ed20101a7e1`, after the final README/Roadmap reconciliation PR #499. The runtime implementation baseline remains merged PR #489 at `c60ea70b342587c7c72af35298e26ef895652a1f`; PR #497 changes evidence generation and CI validation, and PR #499 changes documentation only. Neither changes the GHif API/worker runtime.

- **Pull requests:** At the audit read before this final documentation follow-up was opened, there were zero open PRs. PR #496 merged the post-merge snapshot correction at `13f838098dfaa78456af10f978318609d4ab26b7`; PR #497 merged the evidence-integrity fix at `680a41385fdd9c590858d9c43ba8ff065a3343e6`; PR #499 merged the final evidence/roadmap snapshot at `7485bcfd4175037b669ce3a66e079ed20101a7e1`. PR #498 was closed as superseded. No open PR remains at this audit anchor.
- **Branches:** The live branch endpoint now contains only protected `main` at `7485bcfd4175037b669ce3a66e079ed20101a7e1`; no non-default ref remains. PR #496/#497/#499 branches were auto-deleted. The superseded PR #498 branch was deleted through Gateway GH-005 [request #14291](https://github.com/mojtaba-arvin/github-agent-gateway/issues/14291): DELETE HTTP 204 and exact-ref GET HTTP 404. Gateway verified both changed paths were preserved on `main` and no unique content was discarded. The three earlier historical refs were also retired through GH-005: #14048, #14074 and #14080 each returned terminal `ok`, DELETE HTTP 204 and exact-ref GET HTTP 404. This final documentation follow-up uses an issue-linked branch and will be auto-deleted after merge.
- **Issues:** The audit baseline has 12 open Issues: 11 project/acceptance Issues plus the machine-maintained `bootstrap:state` index #287. Documentation Issue #492 is closed after PR #496 merged and the post-merge inventory/index refresh succeeded. The #287 body is workflow-owned and must not be edited manually.
- **Pending-work automation:** Audit refresh [run #51420596902](https://github.com/mojtaba-arvin/ghif/actions/runs/51420596902) passed on the earlier baseline. The post-PR #496/#492-close refresh [#51434822563](https://github.com/mojtaba-arvin/ghif/actions/runs/51434822563), issue-state refresh [#51440315108](https://github.com/mojtaba-arvin/ghif/actions/runs/51440315108) and latest post-PR #499 refresh [#51444448811](https://github.com/mojtaba-arvin/ghif/actions/runs/51444448811) all passed. Keep #287 read-only.
- **Gateway:** The configured public Gateway is `mojtaba-arvin/github-agent-gateway`, pinned to 0.3.3 at `8b0b156156411db9cc4ba964e71cbe420a0dc75a`. Exact-target GH-022 qualification passed in Gateway #14247. GH-001 request #14262 returned `RESULT_UNCONFIRMED` after an immediate run-ID GET 404; exact target run #51438726286 was later found read-only, completed successfully and its artifact inspected. No retry was sent. Gateway #14262 remains flagged for manual reconciliation; this is a Gateway bookkeeping limitation, not a failed GHif action. GH-005 request #14291 deleted the superseded documentation branch with HTTP 204 and exact-ref GET 404, verifying changed paths preserved on main and no unique content discarded.
- **Native product acceptance:** #433/#306/#310 remain open for cross-repository native iOS acceptance. The later exact-source iOS retest [run #50664753605](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50664753605) completed the OTP HTTP challenge, then timed out while `docker compose exec` read the disposable OTP fixture; subsequent Docker Desktop/Compose diagnostics also timed out. This localizes the failure to the macOS Docker control path, not the Ghif OTP handler or PostgreSQL. GHif PR #435 merged bounded OTP deadlines, privacy-safe diagnostics and pool telemetry; PR #484 added Gateway-correlated local-product dispatch; PR #497 fixed exact-source evidence attribution. The exact historical Linux baseline [run #51438726286](https://github.com/mojtaba-arvin/ghif/actions/runs/51438726286) passed on main `680a41385fdd9c590858d9c43ba8ff065a3343e6` using GHif API/worker images from runtime source `b4edef1926510140d1d6d5641a4515c8093386f0` and VoxPipe source `a09d3bb4057e37a967f9daa88f57e1738799418c`. Its inspected sanitized artifact ID `17708681035` records matching actual/expected VoxPipe SHA, both immutable image digests, `result=passed`, 84 transcript characters and no sensitive material. Real speech processing, transcript projection, isolation, deletion/erasure and cleanup all passed. This completes the GHif-side backend evidence but is not native iOS acceptance. The iOS-owned PR #315 remains dirty at head `4b4d3d230bc966164e375d1b299d7fbbfacd1403` with no exact-head checks; native Simulator, OTP fixture staging, GHif-only WAV upload, transcript projection, app-restart restoration and sanitized artifact remain outstanding.
- **Remote Vault and security:** #99/#109 remain optional draft-contract adapter acceptance gates; #192/#193 remain independent identity/receipt-security gates; #194 remains the independent durability/production-operations gate. The pinned contract is draft `1.0.0-draft.7`, not stable v1.
- **Provider/operator evidence:** #68 requires authoritative provider erasure, off-host backup-expiry and legal-hold evidence. #91 requires an operator-controlled Ghif/VoxPipe deployment, owner-managed credentials and a dedicated test-tenant mapping. Local CI does not satisfy these requirements.
- **Distribution:** The latest recorded API/worker GHCR publication is [run #51387304401](https://github.com/mojtaba-arvin/ghif/actions/runs/51387304401), built from runtime source `c60ea70b342587c7c72af35298e26ef895652a1f`. No SemVer product release, GitHub Release or production deployment is claimed.

This snapshot is anchored to main SHA `7485bcfd4175037b669ce3a66e079ed20101a7e1`, after PR #499 and Gateway-verified branch cleanup. PRs #496, #497 and #499 are merged; PR #498 is closed as superseded; the branch inventory contains only protected `main` and the open-PR inventory is empty at this audit anchor. This final follow-up is documentation-only and does not change the runtime baseline.

The canonical, continuously reconciled task list and evidence are in [the delivery roadmap](docs/ROADMAP.md). The principal remaining gates are:

- **Native product acceptance (#306/#310/#433):** the exact historical GHif API/worker + VoxPipe Linux baseline passed in [run #51438726286](https://github.com/mojtaba-arvin/ghif/actions/runs/51438726286) with inspected immutable-image/source evidence. The remaining gate is the exact-current-head native iOS flow (OTP, Simulator assertions, GHif-only WAV upload, transcript, app restart, sanitized evidence) in the iOS-owned repository. The current iOS PR #315 has base conflicts and no exact-head checks; Linux backend success is not native acceptance.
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
