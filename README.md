# Ghif

## Live repository reconciliation — 2026-12-27

This governance snapshot updates the branch, PR, issue and Bootstrap/Gateway inventory after the 2026-12-26 runtime checkpoint below. The GHif runtime source baseline remains `ca3bac746fd28566b8c4ec94a9407994fe6f8423`. The current `main` SHA at the start of this documentation reconciliation is `62ee8caab27b1c153164d3c6bb25d91155993810`; this PR changes documentation only.

### Delivered maintenance and validation

- **Bootstrap maintenance PR #548** merged at `de5b3736299f1d4e7ef5c0bc6ca5cd4fa5879591`, importing the reviewed 26-path update from immutable Bootstrap source commit `944e2a687ca46dd47eab3f801056e1f9c04024bc`. Issue #546 is closed.
- The exact PR #548 policy run [#52112023881](https://github.com/mojtaba-arvin/ghif/actions/runs/52112023881) passed: Go/race/integration, Compose E2E, container images, documentation validation, commit-message and branch-name checks, changed-path classification, and aggregate policy gate. Branch-name enforcement [#52112023880](https://github.com/mojtaba-arvin/ghif/actions/runs/52112023880) also passed on the canonical replacement ref.
- **Branch resolver compatibility PR #551** merged at `62ee8caab27b1c153164d3c6bb25d91155993810`; Issue #550 is closed. It adds `scripts/validate_branch_name.py` as a thin adapter over the existing canonical `scripts/check_branch_name.py` validator and tests the portable Bootstrap resolver against the same valid/invalid names. The aggregate policy gate [#52113400406](https://github.com/mojtaba-arvin/ghif/actions/runs/52113400406) passed; no naming rule or CI check was weakened.
- Gateway instance qualification was verified against the target's pinned Gateway 0.4.0 source `1adf15e1a814099b07c9430b4a83ce0162de8e26` in Gateway request [#17927](https://github.com/mojtaba-arvin/github-agent-gateway/issues/17927). The attestation digest is `9ea650a1d3bdadcc6efedbd8777136dbe693634f30ad9408819fcdb706820cd2`; the GitHub App installation and required permissions were verified.

### Branch lifecycle and content preservation

- The canonical replacement branch for PR #548 was automatically deleted after merge. The old `chore/issue-546` ref was deleted through Gateway GH-005 request [#17931](https://github.com/mojtaba-arvin/github-agent-gateway/issues/17931): exact expected SHA guard passed, GitHub returned HTTP 204, and exact-ref read-back returned 404.
- Before deletion, all 26 PR #548 changed paths were compared by Git tree/blob SHA against current `main`; all 26 matched. Gateway reported `changed_paths_preserved=true`, `unique_content_discarded=false`, and no discarded unique paths.
- The empty, stale `docs/issue-549-reconcile-repository-state` claim created before PR #551 merged was retired through Gateway GH-005 request [#17945](https://github.com/mojtaba-arvin/github-agent-gateway/issues/17945): it was one commit behind, had zero changed paths and zero unique content, and deletion was verified by HTTP 204 followed by exact-ref HTTP 404. The same canonical ref was then recreated from current `main` `62ee8caab27b1c153164d3c6bb25d91155993810` for this documentation PR.
- This documentation update is delivered by PR #552 from `docs/issue-549-reconcile-repository-state`. That temporary branch is expected to be auto-deleted on merge; the final branch and open-PR inventory is revalidated by the post-merge pending-work refresh.

### Remaining project and acceptance work

After Issues #546 and #550 close, the remaining project/acceptance Issues are #1, #68, #91, #99, #193, #194, #306, #310 and #534. Workflow-owned Issue #287 remains machine-maintained and must not be edited manually. Issue #549 is the documentation reconciliation delivered by this PR.

- **#534:** production trusted-JWKS issuer/key custody, replica rollout, measured cache freshness/revocation propagation, tenant-membership source, key overlap/retirement and emergency-compromise evidence.
- **#193:** production alert receiver, operator key custody/rotation and incident drill, plus deployed edge-proxy redaction. GHif CI incident-drill code is already merged.
- **#194 / #68:** production RPO/RTO, off-host backup expiry and provider-side retention/deletion evidence.
- **#306 / #310:** downstream native iOS Simulator acceptance, including OTP/upload/transcript/restart assertions and sanitized evidence. Independent review remains in the iOS-owned security-review path.
- **#99:** independent Remote Vault stable-v1 contract and consumer acceptance.
- **#91:** optional credentialed provider dispatch remains `status:deferred`; it is not required for the local GHif+VoxPipe product path.

No GHif-owned runtime implementation task is currently identified after PR #551. Do not infer production identity, provider erasure, off-host backup expiry, stable-v1 approval or native iOS acceptance from local CI results.

---

## Final verified repository snapshot — 2026-12-26 (runtime baseline)

The merged runtime source baseline is protected-main commit `ca3bac746fd28566b8c4ec94a9407994fe6f8423`. The documentation-only reconciliation that follows does not change runtime code.

- **Implementation PR #533:** trusted, issuer-scoped JWKS verification is implemented and merged. Exact tested PR head: `8d8de3183a07ed2e02e05fcbdaa2e76819d9ce3a`.
- **Incident-drill PR #532:** alert-delivery integration coverage is merged at `5758369f900b305ceda210fddffc0b418fb02e85`. Issue #193 remains open only for production receiver/key-custody/incident evidence.
- **Published API image:** `ghcr.io/mojtaba-arvin/ghif-api@sha256:da1457d6de044ed457279a40997b77db1864dc07364ffdf592e2d9d5aa16d906`.
- **Published Worker image:** `ghcr.io/mojtaba-arvin/ghif-worker@sha256:bb6e8472fd51e30ff37ecf267bb935ce8768634dc0a5366cfe4f0b4a12f0bea7`.
- **Image evidence:** [publish run #51936963810](https://github.com/mojtaba-arvin/ghif/actions/runs/51936963810) published linux/amd64 and linux/arm64 manifests with SBOM/provenance evidence from the exact merged runtime baseline.

### Exact-head validation

- PR #533 required policy gate [#51936395784](https://github.com/mojtaba-arvin/ghif/actions/runs/51936395784) passed Go/race/integration, static analysis, Compose, multi-architecture containers, docs and repository policy.
- Identity IDN-001..014 [#51936395739](https://github.com/mojtaba-arvin/ghif/actions/runs/51936395739), CRY receipt/cursor [#51936395724](https://github.com/mojtaba-arvin/ghif/actions/runs/51936395724), Kotlin/Swift adapters [#51936395730](https://github.com/mojtaba-arvin/ghif/actions/runs/51936395730), and real local GHif+VoxPipe product E2E [#51936395740](https://github.com/mojtaba-arvin/ghif/actions/runs/51936395740) passed on exact updated PR head `8d8de3183a07ed2e02e05fcbdaa2e76819d9ce3a`.
- PR #532's exact-head Go/race, Compose, container, identity, receipt/cursor, live adapter and real local product E2E checks passed; its required policy gate is [#51935297924](https://github.com/mojtaba-arvin/ghif/actions/runs/51935297924) and product E2E is [#51935297991](https://github.com/mojtaba-arvin/ghif/actions/runs/51935297991).

### Repository inventory and issue state

- After implementation cleanup, the full branch inventory contained only protected `main`; the open-PR inventory was empty. Documentation reconciliation PR #535 merged at `942a50f9c319b9f603f8941a7b75e3a71f211c64`, and its temporary branch was deleted. The post-merge refresh [#51939043910](https://github.com/mojtaba-arvin/ghif/actions/runs/51939043910) confirms `active_issues=[]`, `open_pull_requests=[]` and `unlinked_branches=[]` on that docs commit.
- The superseded 36-commit branch from PR #531 was deleted through Gateway GH-005 after its exact original tree was preserved in annotated archive tag `archive/branches/feat-issue-192-trusted-jwks-cache-de7568225ce1-20261226-v2`. The Gateway result records `archive_tag_used=true`, `unique_content_discarded=false`, an exact-SHA guard and post-delete HTTP 404. The two temporary invalid archive tags were subsequently deleted through Gateway GH-007; only the canonical archive tag remains.
- **Open Issues:** 10 total — 9 project/acceptance Issues (#1, #68, #91, #99, #193, #194, #306, #310 and #534) plus workflow-owned #287. #192 is closed as completed software implementation; production identity acceptance is tracked separately in #534. #91 remains `status:deferred`.
- **Pending-work index:** the post-docs-merge [refresh #51939043910](https://github.com/mojtaba-arvin/ghif/actions/runs/51939043910) passed on docs commit `942a50f9c319b9f603f8941a7b75e3a71f211c64`. Read-back confirmed `active_issues=[]`, `open_pull_requests=[]` and `unlinked_branches=[]`. #287 is workflow-maintained and must never be edited manually.

### Remaining acceptance gates

- **#99 / Remote Vault contract #18:** independent stable-v1 contract and consumer acceptance.
- **#534:** production trusted-JWKS issuer/key custody, replica rollout, measured cache freshness and revocation propagation, tenant-membership source, key retirement and emergency-compromise evidence.
- **#193:** production alert receiver, operator key custody/rotation and incident drill, plus deployed edge-proxy redaction. GHif CI incident-drill code is already merged.
- **#194 / #68:** production RPO/RTO, off-host backup expiry and provider-side retention/deletion evidence.
- **#306 / #310:** downstream native iOS Simulator acceptance.
- **#91:** optional credentialed provider dispatch remains deferred and is not required for the local GHif+VoxPipe product path.

No stable-v1, production identity, provider-erasure, off-host backup-expiry or native iOS acceptance claim is made until the corresponding gates have their required evidence.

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


### Native iOS downstream acceptance — 2026-12-26

The current downstream consumer target is iOS PR [#363](https://github.com/mojtaba-arvin/ios-sim-call-recorder/pull/363), exact head `1fa273d302b3923452fb92b185d45fc7be6c3b91`. Gateway GH-001 qualification was admitted ([request #17403](https://github.com/mojtaba-arvin/github-agent-gateway/issues/17403)). Release Preflight [#51964121037](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/51964121037) passed classification but its matrix was still queued; Product E2E [#51964255822](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/51964255822) was still packaging pinned VoxPipe images at last read-back. The change builds/boots Simulator before Docker, reuses the validated UUID fail-closed, and disables automatic Swift package resolution during destination discovery. Native OTP/upload/transcript/restart assertions and sanitized evidence are **not yet accepted**. GHif #306/#310 remain open; independent human security review #313 remains separate.


### Exact GHif runtime pin reconciliation — 2026-12-26

A stale downstream pin was discovered in iOS PR #363's Product E2E workflow: it referenced GHif `c760a82...` and superseded image digests. The iOS branch now pins current GHif runtime source `ca3bac746fd28566b8c4ec94a9407994fe6f8423`, successful multi-architecture publish [#51936963810](https://github.com/mojtaba-arvin/ghif/actions/runs/51936963810), API image `ghcr.io/mojtaba-arvin/ghif-api@sha256:da1457d6de044ed457279a40997b77db1864dc07364ffdf592e2d9d5aa16d906`, and Worker image `ghcr.io/mojtaba-arvin/ghif-worker@sha256:bb6e8472fd51e30ff37ecf267bb935ce8768634dc0a5366cfe4f0b4a12f0bea7`. The corrected iOS PR #363 head is `1fa273d302b3923452fb92b185d45fc7be6c3b91`. Fresh exact-head Release Preflight and Product E2E have been requested through Gateway [#17409](https://github.com/mojtaba-arvin/github-agent-gateway/issues/17416) and [#17410](https://github.com/mojtaba-arvin/github-agent-gateway/issues/17417). Earlier runs #51964121037/#51964255822 were for the superseded head and are not acceptance evidence for this corrected pin.


The follow-up guardrail-test update is also part of iOS PR #363: its static workflow assertions now require the current `ca3bac746fd28566b8c4ec94a9407994fe6f8423` source pin, publish run #51936963810 and the current API/Worker digests, preventing the old GHif pin from silently returning. Latest iOS PR head after this test alignment: `1fa273d302b3923452fb92b185d45fc7be6c3b91`.


PR #363 is intentionally stacked on PR #354, which is stacked on #352, which is stacked on #349. Preserve that merge order; do not merge #363 directly to `main` ahead of its parents. PR #349 remains gated by the independent human review tracked in iOS #313.


### Post-PR #538 and GH-005 cleanup status — 2026-12-26

- GHif's protected branch inventory is now `main` only and the open-PR inventory is empty. The superseded docs branch from PR #537 was retired through Gateway GH-005 [request #17440](https://github.com/mojtaba-arvin/github-agent-gateway/issues/17440). Gateway verified the expected branch SHA, preserved both changed paths on `main`, deleted the ref (HTTP 204), and verified read-after-delete HTTP 404; no unique content was discarded.
- The post-delete pending-work refresh [#51967946443](https://github.com/mojtaba-arvin/ghif/actions/runs/51967946443) succeeded. Machine index #287 reports `active_issues=[]`, `open_pull_requests=[]`, and `unlinked_branches=[]`, with complete collection coverage.
- Downstream iOS PR #363 is at exact head `70646f90b23ea951f62db52e5813d8e7eac4c8a4`. Its Product E2E workflow and both static guardrail test suites pin current GHif runtime source `ca3bac746fd28566b8c4ec94a9407994fe6f8423`, API image `ghcr.io/mojtaba-arvin/ghif-api@sha256:da1457d6de044ed457279a40997b77db1864dc07364ffdf592e2d9d5aa16d906`, Worker image `ghcr.io/mojtaba-arvin/ghif-worker@sha256:bb6e8472fd51e30ff37ecf267bb935ce8768634dc0a5366cfe4f0b4a12f0bea7`, and publish run #51936963810. Old `c760a82...` source and image pins have been removed.
- Exact-head Release Preflight [#51967258097](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/51967258097): repository policy, Terraform, PostgreSQL 16/17 and audio-analyzer passed; iPhone 16 Simulator boot was in progress, while iPhone 16 Pro and Swift Core were queued at last read-back.
- Exact-head Product E2E [#51967338042](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/51967338042): all pinned VoxPipe image builds and source-attestation packaging passed; live Intel macOS iOS product job was queued at last read-back. Native OTP/upload/transcript/restart assertions and final evidence are not yet accepted.
- Keep GHif #306/#310 open until current-head native iOS acceptance and independent review #313 are complete. Preserve the stacked iOS PR order #349 → #352 → #354 → #363. No GHif-owned software implementation work remains in the pending-work index.


### Downstream iOS live reconciliation — 2026-12-27

This is a read-only status reconciliation; no GHif runtime change or external acceptance is claimed.

- GHif protected `main` is `d20bec124a6540be9ba9916d6149711f6746f4c4`. The complete branch inventory (including the terminal search cursor and direct REST branch list) contains only protected `main`; the open-PR inventory is empty.
- The current pending-work refresh [run #51992601667](https://github.com/mojtaba-arvin/ghif/actions/runs/51992601667) completed successfully on this exact GHif main SHA. Machine index #287 reports complete branch/Issue/PR coverage and empty `active_issues`, `open_pull_requests`, and `unlinked_branches`; it remains workflow-owned and must not be edited manually.
- The downstream iOS stack has advanced beyond the previously recorded PR #363 head. Current open PR heads are: #349 `170473ed6179e1e6ac386faa6340f3082533577b`; #352 `2d9aeb6ff12804d5cc161104a72141953bfa5029`; #354 `4e2709ba9491756c4d68620672a2d27ba0072a39`; #363 `65fcf906b2794661b15770ff2ca40adbf4462ee7`; #370 `0512c59af22647abb05cd834b34bfc0066ccfd69`; and #372 `cea31bf30de9bb1a0f07e3eb40eb7b55b1c9a84f`. Preserve the dependency order documented in iOS #313; do not merge a child out of order.
- Exact-head Release Preflight for PR #372 [run #51996954183](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/51996954183) passed. Exact-head Product E2E [run #51997000930](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/51997000930) remains `in_progress`: pinned VoxPipe image build passed, while the live iOS product job had not reached a terminal result at this read-back. OTP, upload, transcript, restart-restoration, sanitized evidence and cleanup therefore remain unaccepted.
- iOS independent security review #313 remains open. Its latest record says there are zero submitted reviews/review threads and no different authorized human reviewer configured or recorded; the final review must be performed by an authorized human other than the PR author. Do not self-approve or bypass this gate.
- Keep GHif #306/#310 open until the exact-current-head native iOS acceptance and independent review are complete. No GHif-owned software implementation task is currently identified in the pending-work index. Production identity/key custody (#534), alert receiver/key custody (#193), off-host durability/provider erasure (#194/#68), independent Remote Vault contract acceptance (#99), and optional credentialed dispatch (#91) remain distinct operational or external acceptance gates.
