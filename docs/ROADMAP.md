## Live reconciliation — 2026-12-28 (current)

This section supersedes earlier dated status snapshots below. Historical evidence is retained for audit; use this section for the current execution state.

### GHif repository and software state

- Protected default branch: `main` at `ce3b5d8c4e91504220099a906ee8bf6a3c248168` after PR #555, which corrected the documented evidence for the downstream macOS startup timeout. PRs #553–#555 are merged and their temporary branches were automatically deleted; exact ref read-backs returned 404. Documentation consolidation is being delivered by PR #556 from `docs/issue-1-finalize-user-docs`; it is expected to auto-delete on merge. No legacy or unrelated branches remain.
- Generated pending-work Issue [#287](https://github.com/mojtaba-arvin/ghif/issues/287) refreshed at `2026-12-28T09:21:24Z`, before this branch was created. That snapshot reports complete branch/Issue/PR coverage, `active_issues=[]`, `open_pull_requests=[]`, and `unlinked_branches=[]`. It remains machine-maintained; never edit it manually. The main-branch merge/auto-delete event must refresh it again.
- Current open GHif Issues are #1, #306, #310 and generated #287. Previously listed gates #68, #91, #99, #193, #194 and #534 are closed. #91 retains its deferred label; closure does not claim real-provider deployment or credentialed dispatch.
- The published API/worker images still represent the exact GHif runtime baseline `ca3bac746fd28566b8c4ec94a9407994fe6f8423`. Main advanced through documentation, agent skills, Bootstrap/branch-policy metadata and repository governance changes only; no runtime source files changed after the image baseline. Do not describe the runtime image baseline as the current `main` SHA.
- No GHif-owned runtime implementation task is currently identified. The remaining project acceptance is the downstream native iOS consumer path; do not create code branches merely to populate the pending-work index.

### Native iOS acceptance — dependency-ordered state

- The active stacked iOS delivery chain is PR #388 (high-risk push-token parent) → #389 (OTP bridge diagnostics) → #390 (XCTest main-actor isolation) → #391 (Simulator/Xcode) → #392 (verified VoxPipe image) → #393 (CoreSimulator inventory bound) → #398 (pending-upload cleanup hardening). PR #396 is a separate documentation reconciliation PR based directly on iOS `main`, not a parent in this stack. Current #398 head: `455eaf4d4e46b49b9dd41aaa2ea80280de17a4b8`.
- Exact-head Release Preflight [run #52238070752](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/52238070752), attempt 2, passed all 11 jobs, including both iPhone Simulator XCTest jobs, Swift Core, PostgreSQL 16/17, Terraform, audio analyzer and repository policy.
- Exact-head Product E2E [run #52238133528](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/52238133528), attempt 2, remains in progress. It has passed native app/UI-test build, Intel macOS Docker Desktop installation/readiness, Docker runtime verification, GHif image pull/digest verification and VoxPipe image-bundle download. Attestation/source verification and loading the four Linux-built VoxPipe images are in progress.
- Attempt 1's `Start integrated backend` step hit its 420-second deadline. The job log shows the pinned GHif PostgreSQL image pull consumed about 4m44s of that deadline; the VoxPipe bootstrap service started only 37 seconds before timeout. Docker diagnostics show a PostgreSQL backend process (PID 115) exited with code 2 at 07:09:05Z; the postmaster terminated other backends and entered automatic recovery, with the database ready again at 07:09:45Z. The bootstrap container's `die` event occurred at 07:09:49Z, after the 07:09:38Z timeout had terminated the Compose process group, so it was stopped during cleanup—not proven to have failed independently. Its own application logs were not captured; the exact query/operation preceding the backend exit remains unknown.
- Exact-source Linux isolation run [#52262658805](https://github.com/mojtaba-arvin/ghif/actions/runs/52262658805) passed on GHif main with the same VoxPipe source `a09d3bb4057e37a967f9daa88f57e1738799418c` and the same published GHif API/worker image digests used by iOS. It started the real product stack, processed a synthetic WAV through local Faster-Whisper, produced an 84-character transcript, and passed upload/checksum, Consumer API dispatch, ambiguous-response recovery, bounded retry/idempotency, cross-account/tenant isolation, worker restart, deletion/erasure and telemetry checks. Sanitized artifact [#18035788253](https://github.com/mojtaba-arvin/ghif/actions/runs/52262658805/artifacts/18035788253) was downloaded and inspected; it reports `result=passed` and `sensitive_material_included=false`. Disposable services, volumes, networks and local secrets were removed.
- The Linux pass rules out a general incompatibility between the pinned VoxPipe source and published GHif images. The attempt-1 failure is narrowed to the Intel macOS/Docker Desktop/iOS consumer path or a platform-specific startup interaction; attempt 2 remains the required native result.
- The iOS workflow pins VoxPipe source `a09d3bb4057e37a967f9daa88f57e1738799418c`; current VoxPipe `main` is `033fcd0f15116cdd164b037ea27331fc7007abb5`, 72 commits ahead. Do not move the pin to latest main without Consumer API compatibility and exact-head E2E verification.
- iOS Issue #313 remains a genuine independent human security-review gate for PR #388's final consolidated diff. The current review inventory has zero submitted reviews; CODEOWNERS lists only the PR author and no different authorized human reviewer is configured or recorded. Automated checks and author self-review cannot substitute. Keep Auto Merge disabled on the high-risk parent and do not bypass the review gate.
- Keep GHif #306/#310 open until the exact current Product E2E passes OTP, WAV upload, transcript projection, app-restart restoration, sanitized evidence upload/read-back and cleanup, and the independent review is recorded. Do not infer production identity, provider deletion, off-host backup expiry, real-provider dispatch or production RPO/RTO from disposable CI.

---



### Bootstrap/Gateway reconciliation and repository cleanup — 2026-12-27

This entry preserves the historical checkpoints below and records the post-maintenance repository state. The GHif runtime source baseline remains `ca3bac746fd28566b8c4ec94a9407994fe6f8423`; the current source `main` SHA before this documentation-only PR is `62ee8caab27b1c153164d3c6bb25d91155993810`.

#### Completed software and governance work

- **Bootstrap update:** PR #548 merged at `de5b3736299f1d4e7ef5c0bc6ca5cd4fa5879591`, bringing in 26 reviewed paths from immutable Bootstrap source commit `944e2a687ca46dd47eab3f801056e1f9c04024bc`. Issue #546 is closed. Exact-head policy run [#52112023881](https://github.com/mojtaba-arvin/ghif/actions/runs/52112023881) passed Go/race/integration, Compose E2E, container images, documentation, branch and commit checks, and aggregate policy. The replacement branch was auto-deleted after merge.
- **Branch resolver compatibility:** the first branch created after the Bootstrap update exposed a genuine contract mismatch: the portable resolver accepted `scripts/validate_branch_name.py` or `scripts/policy.py::validate_branch`, while GHif's declared policy used `scripts/check_branch_name.py::is_valid_branch_name`. The read-only detector failed closed; no ref mutation was attempted. Issue #550 and PR #551 fixed this with a thin adapter and equivalence tests, without changing the GHif regex or weakening CI. PR #551 merged at `62ee8caab27b1c153164d3c6bb25d91155993810`; its aggregate policy run [#52113400406](https://github.com/mojtaba-arvin/ghif/actions/runs/52113400406) passed. Issue #550 is closed.
- **Gateway qualification:** GHif was qualified against pinned Gateway 0.4.0 at immutable source `1adf15e1a814099b07c9430b4a83ce0162de8e26`, Gateway request [#17927](https://github.com/mojtaba-arvin/github-agent-gateway/issues/17927). Attestation digest: `9ea650a1d3bdadcc6efedbd8777136dbe693634f30ad9408819fcdb706820cd2`; the App installation and required repository permissions were verified.

#### Branch preservation and deletion evidence

- The original `chore/issue-546` branch was superseded by canonical `chore/issue-546-update-shared-template` and the exact same head SHA `949f96e22a6e002a73a413bc6bcf2ac7c5040262` was merged via PR #548. A Git tree/blob SHA comparison proved all 26 changed paths identical on `main`.
- Gateway GH-005 request [#17931](https://github.com/mojtaba-arvin/github-agent-gateway/issues/17931) deleted only `heads/chore/issue-546` under the exact SHA/default-branch guards. The delete returned HTTP 204 and the exact-ref read-back returned 404. Gateway reported `changed_paths_preserved=true`, `unique_content_discarded=false`, and no discarded unique paths.
- The empty `docs/issue-549-reconcile-repository-state` ref was initially based on the previous main SHA before PR #551 merged. Gateway GH-005 request [#17945](https://github.com/mojtaba-arvin/github-agent-gateway/issues/17945) verified it was one commit behind with zero changed paths, deleted it with HTTP 204 and confirmed 404. The same canonical ref was recreated from the updated main SHA for this documentation PR.
- This documentation reconciliation is delivered by PR #552 under Issue #549. Its branch is expected to auto-delete after merge; the final branch/open-PR inventory and pending-work index are read back after merge.

#### Dependency-ordered remaining acceptance gates

1. **Production identity — #534.** Software JWKS implementation is complete. Remaining work is production issuer/key custody, rollout across replicas, measured cache freshness/revocation propagation, tenant-membership source, key overlap/retirement and emergency-compromise evidence.
2. **Alert delivery operations — #193.** CI incident-drill code is merged. Production receiver configuration, operator key custody/rotation, live delivery/retry evidence, incident drill and deployed edge-proxy redaction remain.
3. **Durability/provider guarantees — #194 / #68.** Production RPO/RTO, off-host backup expiry and provider-side retention/deletion receipts remain independent operational gates.
4. **Native iOS consumer acceptance — #306 / #310.** The downstream Simulator flow must pass OTP, upload, transcript projection, restart restoration and sanitized evidence. Keep independent human security review in the iOS-owned issue path; do not self-review or bypass it.
5. **Remote Vault stable-v1 — #99.** Independent contract/consumer acceptance remains separate from GHif local adapter CI.
6. **Optional provider dispatch — #91.** Remains `status:deferred`; credentialed external dispatch is not a prerequisite for the local GHif+VoxPipe product path.

After PR #551, no GHif-owned runtime implementation task is currently identified. Issue #287 remains workflow-maintained; never edit it manually. Do not claim production identity, provider erasure, off-host backup expiry, stable-v1 approval or native iOS acceptance from local CI alone.

---

### Downstream iOS live reconciliation — 2026-12-27

This is a read-only status reconciliation; no GHif runtime change or external acceptance is claimed.

- GHif protected `main` is `d20bec124a6540be9ba9916d6149711f6746f4c4`. The complete branch inventory (including the terminal search cursor and direct REST branch list) contains only protected `main`; the open-PR inventory is empty.
- The current pending-work refresh [run #51992601667](https://github.com/mojtaba-arvin/ghif/actions/runs/51992601667) completed successfully on this exact GHif main SHA. Machine index #287 reports complete branch/Issue/PR coverage and empty `active_issues`, `open_pull_requests`, and `unlinked_branches`; it remains workflow-owned and must not be edited manually.
- The downstream iOS stack has advanced beyond the previously recorded PR #363 head. Current open PR heads are: #349 `170473ed6179e1e6ac386faa6340f3082533577b`; #352 `2d9aeb6ff12804d5cc161104a72141953bfa5029`; #354 `4e2709ba9491756c4d68620672a2d27ba0072a39`; #363 `65fcf906b2794661b15770ff2ca40adbf4462ee7`; #370 `0512c59af22647abb05cd834b34bfc0066ccfd69`; and #372 `cea31bf30de9bb1a0f07e3eb40eb7b55b1c9a84f`. Preserve the dependency order documented in iOS #313; do not merge a child out of order.
- Exact-head Release Preflight for PR #372 [run #51996954183](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/51996954183) passed. Exact-head Product E2E [run #51997000930](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/51997000930) remains `in_progress`: pinned VoxPipe image build passed, while the live iOS product job had not reached a terminal result at this read-back. OTP, upload, transcript, restart-restoration, sanitized evidence and cleanup therefore remain unaccepted.
- iOS independent security review #313 remains open. Its latest record says there are zero submitted reviews/review threads and no different authorized human reviewer configured or recorded; the final review must be performed by an authorized human other than the PR author. Do not self-approve or bypass this gate.
- Keep GHif #306/#310 open until the exact-current-head native iOS acceptance and independent review are complete. No GHif-owned software implementation task is currently identified in the pending-work index. Production identity/key custody (#534), alert receiver/key custody (#193), off-host durability/provider erasure (#194/#68), independent Remote Vault contract acceptance (#99), and optional credentialed dispatch (#91) remain distinct operational or external acceptance gates.

---

## Final verified repository snapshot — 2026-12-26 (runtime baseline)

The merged GHif runtime source baseline is protected-main commit `ca3bac746fd28566b8c4ec94a9407994fe6f8423`. This reconciliation changes documentation only.

### Delivered implementation and exact-head evidence

- **PR #532** merged alert-delivery incident-drill integration coverage. Exact tested head `91bc9e2419e848cd98efe561c5421504df5f886e); required policy gate [#51935297924](https://github.com/mojtaba-arvin/ghif/actions/runs/51935297924) and real local GHif+VoxPipe product E2E [#51935297991](https://github.com/mojtaba-arvin/ghif/actions/runs/51935297991) passed, alongside Go/race, Compose, containers, IDN, CRY and Kotlin/Swift adapters.
- **PR #533** implemented trusted issuer-scoped JWKS verification and merged at runtime baseline `ca3bac746fd28566b8c4ec94a9407994fe6f8423`. Exact tested updated head `8d8de3183a07ed2e02e05fcbdaa2e76819d9ce3a`.
- Exact PR #533 checks passed: aggregate Go/race/static/Compose/container/docs/policy [#51936395784](https://github.com/mojtaba-arvin/ghif/actions/runs/51936395784), IDN-001..014 [#51936395739](https://github.com/mojtaba-arvin/ghif/actions/runs/51936395739), CRY receipt/cursor [#51936395724](https://github.com/mojtaba-arvin/ghif/actions/runs/51936395724), Kotlin/Swift adapters [#51936395730](https://github.com/mojtaba-arvin/ghif/actions/runs/51936395730), and real local GHif+VoxPipe product E2E [#51936395740](https://github.com/mojtaba-arvin/ghif/actions/runs/51936395740).
- The old local-key-set-only trust-profile decision was not left as an owner blocker. GHif now implements the normative trusted-JWKS path: out-of-band issuer/JWKS configuration, strict Ed25519 key validation, bounded cache/fetch/refresh, unknown-`kid` refresh, fail-closed outage behavior, readiness gating and cache invalidation.

### Published images

- API: `ghcr.io/mojtaba-arvin/ghif-api@sha256:da1457d6de044ed457279a40997b77db1864dc07364ffdf592e2d9d5aa16d906`.
- Worker: `ghcr.io/mojtaba-arvin/ghif-worker@sha256:bb6e8472fd51e30ff37ecf267bb935ce8768634dc0a5366cfe4f0b4a12f0bea7`.
- [Publish run #51936963810](https://github.com/mojtaba-arvin/ghif/actions/runs/51936963810) published multi-architecture linux/amd64 and linux/arm64 manifests with SBOM and provenance evidence from the exact merged runtime source.

### Branch, PR and workflow inventory

- After PR #532/#533 merged and obsolete work was retired, the full branch inventory contained only protected `main`; the open-PR inventory was empty. Documentation reconciliation PR #535 merged at `942a50f9c319b9f603f8941a7b75e3a71f211c64`, and its temporary branch was deleted. The post-merge refresh [#51939043910](https://github.com/mojtaba-arvin/ghif/actions/runs/51939043910) confirms `active_issues=[]`, `open_pull_requests=[]` and `unlinked_branches=[]` on that docs commit.
- PR #531's 36-commit branch was not rewritten. Its exact old tip `de7568225ce1f669a993af4bf3394c7f467c3d4b` was preserved in annotated archive tag `archive/branches/feat-issue-192-trusted-jwks-cache-de7568225ce1-20261226-v2`, then deleted through Gateway GH-005 request [#17290](https://github.com/mojtaba-arvin/github-agent-gateway/issues/17290). The terminal result confirms DELETE HTTP 204, exact-ref GET HTTP 404, `expected_sha_guard=true`, `archive_tag_used=true` and `unique_content_discarded=false`. The two malformed temporary archive tags were removed through Gateway GH-007 requests [#17293](https://github.com/mojtaba-arvin/github-agent-gateway/issues/17293) and [#17294](https://github.com/mojtaba-arvin/github-agent-gateway/issues/17294); the canonical archive tag is the only retained archive tag.
- The post-docs-merge pending-work refresh [#51939043910](https://github.com/mojtaba-arvin/ghif/actions/runs/51939043910) passed on docs commit `942a50f9c319b9f603f8941a7b75e3a71f211c64`. Read-back of machine-maintained Issue #287 confirmed `active_issues=[]`, `open_pull_requests=[]` and `unlinked_branches=[]`. Do not edit #287 manually.

### Open Issues and dependency-ordered acceptance

There are 10 open Issues: 9 project/acceptance Issues (#1, #68, #91, #99, #193, #194, #306, #310 and #534) plus machine-maintained #287.

1. **Identity production acceptance — #534 / Remote Vault #18.** The software implementation is complete; production issuer/key custody, rollout across replicas, cache freshness, revocation propagation, tenant-membership source, key overlap/retirement and emergency-compromise timing require a dedicated issuer and deployment evidence. GHif #192 is closed as completed software implementation.
2. **Alert delivery operations — #193.** CI incident-drill coverage is merged. Production receiver configuration, key custody/rotation, operator incident drill and deployed edge-proxy redaction remain.
3. **Production durability and provider guarantees — #194 / #68.** RPO/RTO, off-host backup expiry and provider-side retention/deletion evidence remain real operational acceptance gates.
4. **Native iOS downstream acceptance — #306 / #310.** Keep open until the exact-source Simulator workflow, OTP/upload/transcript/restart assertions, sanitized evidence upload/cleanup and separate human security review pass.
5. **Stable-v1 umbrella and contract acceptance — #1 / #99.** Keep release acceptance distinct from local CI completion; the contract repository owns independent consumer acceptance.
6. **Optional credentialed provider dispatch — #91.** Remains deferred and is not a prerequisite for the local GHif+VoxPipe product workflow.

No known GHif-owned software implementation task remains in the generated pending-work index. The open Issues above represent production, provider, contract or downstream native-client acceptance; disposable CI success is not a substitute for those gates.

---

## Historical live snapshot — 2026-12-24 (superseded by the 2026-12-26 snapshot above)

This snapshot is anchored to protected `main` at `7485bcfd4175037b669ce3a66e079ed20101a7e1`, after the final README/Roadmap reconciliation PR #499. The runtime implementation baseline remains merged PR #489 at `c60ea70b342587c7c72af35298e26ef895652a1f`; PR #497 changes evidence generation and CI verification, and PR #499 changes documentation only. Neither changes the GHif API/worker runtime.

### Repository and automation state

- Default branch: protected `main`, audit SHA `7485bcfd4175037b669ce3a66e079ed20101a7e1`.
- PR #496 merged the post-merge snapshot correction at `13f838098dfaa78456af10f978318609d4ab26b7`; PR #497 merged the evidence-integrity fix at `680a41385fdd9c590858d9c43ba8ff065a3343e6`; PR #499 merged the final README/Roadmap snapshot at the current SHA. PR #498 was closed as superseded. All corresponding merged/retired branches are absent. At the audit read before this final documentation follow-up branch was opened, the branch endpoint contained only protected `main` and the open-PR inventory was empty.
- Open Issues at this audit read: 12 total — 11 project/acceptance Issues plus machine-maintained pending-work index #287. Documentation Issue #492 is closed after PR #496 merged and the post-merge inventory/index refresh succeeded. Issue #1 remains the umbrella; #287 is workflow-owned and read-only.
- Pending-work refresh [run #51434822563](https://github.com/mojtaba-arvin/ghif/actions/runs/51434822563) passed after the PR #496 merge and #492 closure. Issue-state refresh [run #51440315108](https://github.com/mojtaba-arvin/ghif/actions/runs/51440315108) and latest post-PR #499 refresh [run #51444448811](https://github.com/mojtaba-arvin/ghif/actions/runs/51444448811) also passed. Do not edit #287 manually.
- Gateway pin: 0.3.3 at immutable source `8b0b156156411db9cc4ba964e71cbe420a0dc75a`; configured public Gateway is `mojtaba-arvin/github-agent-gateway`. Exact-target GH-022 qualification passed in Gateway #14247. Historical GH-005 branch cleanups #14048, #14074 and #14080 each returned terminal `ok`, DELETE HTTP 204 and exact-ref GET HTTP 404.
- Gateway GH-001 request #14262 accepted the dispatch POST but its immediate run-ID GET returned 404, so Gateway recorded `RESULT_UNCONFIRMED` and `retry_authorized=false`. No redispatch occurred. The exact target run #51438726286 was later found read-only, completed successfully and its artifact was inspected. Gateway #14262 remains flagged for manual reconciliation; this is a Gateway bookkeeping limitation, not a failed target action.
- Gateway GH-005 request [#14291](https://github.com/mojtaba-arvin/github-agent-gateway/issues/14291) deleted the superseded documentation branch with DELETE HTTP 204 and exact-ref GET HTTP 404. Gateway verified the two changed paths were preserved on `main` and no unique content was discarded.

### Branch lifecycle inventory

After PR #499 merged and Gateway GH-005 request #14291 completed, the live branch endpoint contained only protected `main` at `7485bcfd4175037b669ce3a66e079ed20101a7e1`; the open-PR inventory was empty. PRs #496, #497 and #499 were auto-deleted on merge. Superseded PR #498 was closed; its remaining branch was deleted through Gateway GH-005 with DELETE HTTP 204 and exact-ref GET HTTP 404. The Gateway result records `changed_paths_preserved=true`, `preserved_on_default_branch=true` and `unique_content_discarded=false`. This final documentation follow-up uses `docs/issue-433-finalize-post-merge-snapshot`; preserve it through review and merge, then verify its exact-ref absence. If automatic deletion does not occur, use Gateway GH-005 rather than a direct ref-delete call.

### Exact-pin Linux E2E evidence

- Evidence writer fix PR #497 merged after exact-head Go/race/integration, Compose E2E, multi-architecture container validation, local-product-bootstrap unit tests and local-product E2E all passed. Its PR-head E2E [run #51436706526](https://github.com/mojtaba-arvin/ghif/actions/runs/51436706526) produced an inspected artifact with matching actual/expected VoxPipe SHA `1b5c16fc2e5d12cccbf26ba88b2aa9243b127ec0` and matching GHif checkout/runtime SHA `240d017255545dd858c916a66746de58a67ce2b5`.
- The exact historical Linux baseline [run #51438726286](https://github.com/mojtaba-arvin/ghif/actions/runs/51438726286) passed on main SHA `680a41385fdd9c590858d9c43ba8ff065a3343e6`. Inspected sanitized artifact `ghif-local-voxpipe-acceptance` (ID `17708681035`) records:
  - GHif runtime source: `b4edef1926510140d1d6d5641a4515c8093386f0`.
  - API image: `ghcr.io/mojtaba-arvin/ghif-api@sha256:574a663eb01fcb33a4c166ca599a4f9df899c07391af0dce14470236eb8946d5`.
  - Worker image: `ghcr.io/mojtaba-arvin/ghif-worker@sha256:fb2227408f8aff5789a05e504752391731dcbbbe91f3b1fdc937087be5e1bec2`.
  - Actual and expected VoxPipe source: both `a09d3bb4057e37a967f9daa88f57e1738799418c`.
  - `result=passed`, 84 transcript characters, `sensitive_material_included=false`.
- Real local speech processing, transcript projection, tenant/account isolation, deletion/erasure reconciliation, sanitized artifact upload and disposable-resource cleanup all passed. The first run's artifact had a hard-coded stale VoxPipe SHA; PR #497 fixed the evidence generator and the exact-pin rerun above is the corrected acceptance evidence.
- This proves the historical Linux backend path; it does not prove native iOS Simulator behavior or replace the iOS-owned test harness.

### Historical dependency-ordered acceptance backlog — 2026-12-24

1. **Native product acceptance — #433, #306, #310.** GHif-side exact-pin Linux evidence is complete. The remaining vertical slice is cross-repository native iOS acceptance: OTP fixture staging, native Simulator assertions, GHif-only WAV upload, transcript projection, app-restart restoration and sanitized evidence. The later exact-source iOS Product E2E [run #50664753605](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50664753605) completed the OTP HTTP challenge, then timed out on the separate `docker compose exec ... /ghif local-otp-read` fixture-read operation (20-second bound); subsequent Docker/Compose diagnostics also timed out. This supports a macOS Docker Desktop control-plane failure, not a GHif handler/PostgreSQL failure. The iOS-owned PR #315 remains dirty at head `4b4d3d230bc966164e375d1b299d7fbbfacd1403` with no exact-head checks. Do not treat Linux success as native acceptance or change GHif OTP runtime without new backend-specific evidence.
2. **Remote Vault adapter — #99 and #109.** The adapter remains opt-in and disabled by default; the pinned public contract is draft `1.0.0-draft.7`, not stable v1. #109's remaining gap is shared Kotlin/Swift assertions for `error.request_id` and `X-Request-Id`; reconcile that contract-test gap with the contract owner. Do not duplicate merged Go behavior or invent contract fields.
3. **Identity and receipt security — #192 and #193.** Implementation and Go vector slices are merged. Remaining work is independent acceptance of the configured local-key-set trust profile (or a trusted-JWKS implementation if rejected), measured rollout/cache/revocation/compromise bounds, explicit live vector-ID evidence, operational key-custody/compromise/retirement drills, deployed edge-proxy redaction and production alert delivery. Do not claim stable-v1 approval.
4. **Durability — #194.** DUR-001..015 has disposable PostgreSQL/MinIO crash/restart evidence. Remaining acceptance is independent Remote Vault Contract #19 review, production storage guarantees, measured RPO/RTO, provider erasure and off-host backup-expiry evidence. Disposable CI is not production recovery certification.
5. **Provider/operator acceptance — #68 and #91.** #68 requires authoritative provider-side erasure receipts, historical/off-host backup expiry and legal-hold evidence. #91 requires an operator-controlled Ghif/VoxPipe deployment, owner-managed least-privilege OIDC credentials and explicit test-tenant mapping. Do not fabricate these inputs or claim success from fake-provider/local-only tests.
6. **Umbrella and live documentation — #1 and #492.** #1 remains the product umbrella. #492 is closed after PR #496 merged and the final post-merge pending-work refresh succeeded. Keep #287 as the workflow-owned read model; do not edit it manually.

### Distribution and release boundary

The latest recorded multi-architecture GHCR API/worker publication is [run #51387304401](https://github.com/mojtaba-arvin/ghif/actions/runs/51387304401), built from runtime source `c60ea70b342587c7c72af35298e26ef895652a1f`. It is not a SemVer product release, GitHub Release or production deployment. Continue to deploy by immutable OCI digest, not by the moving `main` tag.

### Next verifiable actions

1. Resolve the iOS-owned PR #315 base conflicts, obtain exact-head checks and run native Simulator acceptance for OTP, GHif-only WAV upload, transcript projection, app restart and sanitized artifacts. Keep #433/#306/#310 open until that evidence exists.
2. Reconcile the optional draft-contract adapter gap with the Remote Vault contract owner (#99/#109), then obtain independent trust-profile, receipt-security and durability acceptance (#192/#193/#194).
3. Obtain authoritative provider erasure/backup/legal-hold evidence (#68) and operator-controlled deployment/credential/test-tenant evidence (#91).
4. Keep #1 as the umbrella and #287 as the read-only work index. No further GHif OTP/runtime changes are justified without new backend-specific evidence.

---

## Historical live snapshot — 2026-12-23 (post-PR #478 and Gateway cleanup)

At that earlier snapshot, the execution authority was protected `main` SHA `3dd8da6aff32f9b53dbc85659c2696ae07fc6ea3`. PR #478 is a documentation-only roadmap reconciliation merged after exact-head Pull Request Policy and documentation validation [run #51322692978](https://github.com/mojtaba-arvin/ghif/actions/runs/51322692978); it does not change runtime code or invalidate the exact implementation/conformance evidence below.

- **Identity and contract conformance:** PR [#476](https://github.com/mojtaba-arvin/ghif/pull/476) merged after exact-head Pull Request Policy [#51321862738](https://github.com/mojtaba-arvin/ghif/actions/runs/51321862738) and IDN-001..014 integration [#51321862822](https://github.com/mojtaba-arvin/ghif/actions/runs/51321862822) passed. The same tested tree passed Remote Vault Kotlin/Swift live adapter conformance [#51321862752](https://github.com/mojtaba-arvin/ghif/actions/runs/51321862752) against disposable services and pinned Remote Vault Contract `1.0.0-draft.7`. The merge tree is identical to the tested tree. IDN-007 remains partial (no remote JWKS refresh/cache); IDN-012 awaits independent acceptance of the out-of-band local-key-set trust profile or a decision to implement trusted JWKS; IDN-013 still requires measured rollout/cache/revocation/compromise bounds. These are implementation and draft-contract adapter results, not stable-v1 or production trust acceptance.
- **Receipt and cursor security:** exact-main CRY-001..016 [run #51306756664](https://github.com/mojtaba-arvin/ghif/actions/runs/51306756664) passed 16 PASS, 0 FAIL, 0 SKIP on main SHA `25deb8988c41e1f19bb180ad383f38418892f234`. Later changes through current main are documentation-only for this runtime path. CRY-008 still needs operator key-custody, compromise, retirement and alert drills; CRY-016 still needs deployed edge-proxy/load-balancer redaction evidence. Production alert delivery, provider erasure and off-host backup expiry remain independent.
- **Durability:** post-fix exact-main DUR-001..015 [run #51308155662](https://github.com/mojtaba-arvin/ghif/actions/runs/51308155662) passed 15 PASS, 0 FAIL, 0 SKIP on main SHA `d3b3015ee10a0e69b6e9a1b46a75d39d7289c9f9`. The log contains literal contract-profile and PostgreSQL/MinIO digest metadata with no shell command-substitution warnings. Current main's later PR #470, #476 and #478 changes are documentation-only; independent Contract #19 acceptance and production RPO/RTO/provider-erasure/backup-expiry evidence remain open.
- **Distribution:** exact-main multi-architecture API/worker GHCR publication [#51306807224](https://github.com/mojtaba-arvin/ghif/actions/runs/51306807224) passed for source SHA `d3b3015ee10a0e69b6e9a1b46a75d39d7289c9f9`. API digest is `sha256:c1af6df0449b3042227d3ce327e8ae4ecddfb51a2ffa58c9847471f8b96bb7e5`; Worker digest is `sha256:a107ea01ab11dde448267539c1d9253c9470af3842a401f6b416827b8259c1a4`. Provenance attestations were signed via public Sigstore and uploaded to Rekor and GitHub/GHCR. These immutable snapshots are not a SemVer release or production deployment.
- **Operator acceptance:** Issue #91 remains open. The connected Railway workspace has no Ghif/VoxPipe project or deployment; no cloud resources or credentials were created. Real provider dispatch/retrieval/restart/revocation still requires an operator-controlled worker deployment, its secret manager and a dedicated test-tenant mapping. Run the existing `scripts/real_provider_preflight.py` from that deployment network; a GitHub-hosted credential store is not an acceptable substitute.
- **Provider deletion and backup retention:** #68 remains open. Ghif must retain `provider_pending` / `retention_exception` until authoritative provider receipts, backup-expiry and legal-hold evidence exist. Deepgram MIP opt-out is not a historical deletion receipt.
- **Remote Vault gates:** #99/#109 remain optional draft.7 adapter/deletion-status acceptance issues. #192 now has passing exact-head IDN vectors and adapter conformance, but independent trust-profile acceptance and operational bounds remain. #193 retains CRY-008/016 operational gaps and production alert/erasure/backup gates. #194 retains independent Contract #19 and production RPO/RTO/provider/backup evidence. None of these optional gates should be misrepresented as a failure of the self-hosted core.
- **Native product acceptance:** GHif #433/#306/#310 remain open for downstream native iOS acceptance. iOS protected `main` is currently `223a0eeb595306ac9d087be4a787a307bf983a38`; PR [#315](https://github.com/mojtaba-arvin/ios-sim-call-recorder/pull/315) remains at head `4b4d3d230bc966164e375d1b299d7fbbfacd1403` and is 62 commits ahead / 9 behind. The compare from common ancestor `899514075123acedf1e6ed32540853b5ccf30e70` identifies four overlapping paths requiring reconciliation: `.github/workflows/release-preflight.yml`, `scripts/tests/test_release_preflight_matrix_gates.py`, `scripts/tests/test_validate_repo_policy.py`, and `scripts/validate_repo_policy.py`. GitHub mergeability is currently `unknown`, not a confirmed conflict result, and the exact head has zero check runs. Preserve exact-head Release Preflight/Product E2E and independent human review #313. Do not infer native acceptance from backend or adapter CI.
- **Pull request and branch lifecycle:** no GHif PRs are open, and the complete branch inventory contains only protected `main` at `3dd8da6aff32f9b53dbc85659c2696ae07fc6ea3`. Gateway GH-005 [#13384](https://github.com/mojtaba-arvin/github-agent-gateway/issues/13384) discarded the rejected operator-preflight branch after preserving no unique useful implementation; Gateway [#13391](https://github.com/mojtaba-arvin/github-agent-gateway/issues/13391) and [#13392](https://github.com/mojtaba-arvin/github-agent-gateway/issues/13392) deleted the two history-only documentation refs. All three returned terminal success and exact-ref HTTP 404 read-backs. The history-only refs had no unique tree content; their useful documentation was merged through PR #476.
- **Backlog:** #1, #68, #91, #99, #109, #192, #193, #194, #306, #310 and #433 remain open; #287 is machine-maintained pending-work state, not project backlog. #468, #473 and #477 are closed as completed. Issues tied to independent provider, contract, production or native acceptance remain open until their own evidence exists.
- **Release boundary:** no GitHub Release, product SemVer version, production deployment, provider-side deletion, off-host backup expiry, App Store/Play publication or production RPO/RTO is implied by these CI results.

### Next verifiable actions

1. Keep the optional Remote Vault security/durability gates distinct from core self-hosted acceptance; record independent contract decisions and production/operator evidence when supplied.
2. Continue the native iOS conflict reconciliation and exact-head acceptance in the iOS owning repository; keep #433/#306/#310 open until the native workflow and independent review pass.
3. Refresh the pending-work index after the documentation merge; the current branch inventory is already clean and no Gateway deletion request remains outstanding.


---

## Historical live snapshot — 2026-12-22 (superseded by the 2026-12-26 snapshot above)

This snapshot records the live repository state observed on 2026-12-22 against protected `main` at `52e7132bc34f8321edf17e627653a0e27dcdcced`. Earlier snapshots remain historical and must not be interpreted as current state.

- **Latest merge and distribution:** roadmap/native-acceptance reconciliation PR [#459](https://github.com/mojtaba-arvin/ghif/pull/459) merged by squash at `52e7132bc34f8321edf17e627653a0e27dcdcced`, following Bootstrap baseline PR [#456](https://github.com/mojtaba-arvin/ghif/pull/456). The exact-head Pull Request Policy and multi-architecture container publication evidence for #456 remains recorded above in prior history; the latest machine-maintained pending-work refresh [#50996138782](https://github.com/mojtaba-arvin/ghif/actions/runs/50996138782) completed successfully on this exact current main SHA. This is not a new product release or production deployment.
- **Pull-request and branch lifecycle:** a complete live branch inventory returns only protected `main`; the open-PR inventory returns zero. There are no GHif non-default branches to merge, preserve, or delete, so no Gateway branch-deletion request is warranted. Earlier historical refs remain historical; do not infer new cleanup work from their old snapshots.
- **Machine-maintained pending-work index:** Issue [#287](https://github.com/mojtaba-arvin/ghif/issues/287) is the reserved Bootstrap state read model, not project backlog. Its latest generation reports complete issue/PR/branch coverage, no active claims, no open PR heads, and no unlinked branches.
- **Product/native acceptance:** keep [#433](https://github.com/mojtaba-arvin/ghif/issues/433), [#306](https://github.com/mojtaba-arvin/ghif/issues/306), and [#310](https://github.com/mojtaba-arvin/ghif/issues/310) open. GHif's bounded OTP diagnostics and local Compose regression from PR [#435](https://github.com/mojtaba-arvin/ghif/pull/435) are already merged and validated; no new GHif handler or persistence defect is established by the downstream evidence. The live iOS PR [#315](https://github.com/mojtaba-arvin/ios-sim-call-recorder/pull/315) has since advanced to exact head `4b4d3d230bc966164e375d1b299d7fbbfacd1403` on `feat/issue-248-push-token-client-mainline`. At this audit, its exact-head check-runs endpoint returned zero checks, commit status was pending with zero contexts, and no Actions run was associated with that exact SHA. Therefore the latest iOS head has no verified Product E2E or Release Preflight result yet. Independent human review [iOS #313](https://github.com/mojtaba-arvin/ios-sim-call-recorder/issues/313) remains mandatory for the high-risk push-token/session changes. Do not infer native XCTest, GHif-only WAV upload, transcript projection, app-restart restoration, or end-to-end acceptance from GHif backend/image success or older iOS-head runs.
- **Independent gates:** #68 provider-side erasure/backup expiry and #91 credentialed operator deployment still require authoritative provider/operator evidence. #99/#109/#192/#193/#194 remain optional Remote Vault/security/durability acceptance work; they do not block the self-hosted recording core unless the integration is explicitly enabled. Do not claim provider erasure, off-host backup expiry, production RPO/RTO, or stable Remote Vault v1 from local CI.
- **Live backlog:** the current open project Issues are #1, #68, #91, #99, #109, #192, #193, #194, #306, #310, and #433. Issue #287 is the machine-maintained state index, not project work. Preserve each independent acceptance boundary; do not close an Issue solely because a related implementation PR merged.


## Historical live snapshot — 2026-12-21 (superseded by the 2026-12-26 snapshot above)

Protected `main` is at `9b5fcfad397629ef8f5fe4bf066d4399bab62b19`. This section supersedes the earlier 2026-12-21 pre-merge snapshot below; older entries remain historical.

- **Roadmap reconciliation:** PR [#447](https://github.com/mojtaba-arvin/ghif/pull/447) merged by squash after the required Pull request policy workflow [#50717014004](https://github.com/mojtaba-arvin/ghif/actions/runs/50717014004) succeeded. Merge commit: `9b5fcfad397629ef8f5fe4bf066d4399bab62b19`. The merged content records the latest iOS Product E2E evidence and keeps native acceptance open.
- **Branch lifecycle:** repository setting `delete_branch_on_merge` is enabled. A fresh post-merge inventory nevertheless still lists three stale non-default refs: `docs/issue-433-otp-retest-roadmap` at `f1fd97763c787b02f530fc49031afa6dfdc20772`, `work/issue-433-execution` at `59f6f505544113e6a393cded9cbe7e4a66e58135`, and `work/issue-433-roadmap-finalization` at `557c9f7b78bac4c52da6b5bb3b95659211d7c0e3`. The merged PR's canonical head was `docs/issue-433-reconcile-otp-native-evidence`; that ref is no longer listed after merge. The three remaining refs are not assumed deleted; GH-005 must revalidate exact refs, unique content, open-PR/issue dependencies, protection and active runs before deletion.
- **Next product priority:** continue #433/#306/#310 from the newest exact-source iOS evidence. The latest known PR #315 Product E2E failure is in iOS fixture-helper tests before Docker startup; fix belongs to iOS #319. Keep native acceptance open until fixture staging, native XCTest, GHif-only WAV upload, transcript projection, app-restart restoration and sanitized evidence pass on one exact PR head.
- **Other open gates:** #68 and #91 remain external/operator evidence; #99/#109/#192/#193/#194 remain independent optional Remote Vault/security/durability acceptance. None is to be represented as local-core acceptance.

---

# Ghif roadmap (2026-12)

## Historical live snapshot — 2026-12-21 (post-OTP native retest; superseded by the 2026-12-26 snapshot above)

This is the current execution authority as of protected `main` at `8597e18e558ec60aef4a26c1747f3805a7923da5`. Earlier snapshots below are historical.

- **Branch lifecycle:** the pre-work audit of protected `main` at `8597e18e558ec60aef4a26c1747f3805a7923da5` found only protected `main` and no open PRs. This execution transferred the reconciled roadmap to canonical branch `docs/issue-433-reconcile-otp-native-evidence` and opened PR [#447](https://github.com/mojtaba-arvin/ghif/pull/447). Superseded PR #444 was closed without merging; its exact content is preserved in #447. Keep this branch until #447 passes the required policy gate and merges, then verify GitHub's post-merge auto-deletion.
- **GHif OTP implementation:** PR [#435](https://github.com/mojtaba-arvin/ghif/pull/435) is merged at `e51dcce7bc2ecca837ee46630c2369e952e59877`. Its bounded 8-second OTP request deadline, privacy-safe stage timing, PostgreSQL pool metrics, bounded delivery-failure marking, and integration regressions passed exact-head GHif validation. Do not increase server timeouts or change OTP persistence based only on downstream Docker CLI failures.
- **Latest exact-source native retest:** iOS Product E2E [run #50664753605](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50664753605) is terminal failure on iOS PR #315 head `faac5f9e93cdb3112b0a1d61bc1122f21246a212`, using GHif runtime source `e51dcce7bc2ecca837ee46630c2369e952e59877` and VoxPipe source `a09d3bb4057e37a967f9daa88f57e1738799418c`. Integrated GHif API/worker, both PostgreSQL services and VoxPipe workflow worker passed readiness; WAV generation and native app/UI-test build passed. The OTP HTTP challenge request progressed successfully; the next operation, `docker compose exec ... ghif-api /ghif local-otp-read`, timed out after 20 seconds (`TimeoutExpired`). The subsequent sanitized diagnostics artifact [#17383681036](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50664753605/artifacts/17383681036) records 15-second Docker Compose service-snapshot and storage-summary timeouts, seven missing container-log lookups, and 96 GiB free on the runner root filesystem. Cleanup exceeded its 45-second bound and the runner later terminated orphaned Docker Desktop/`com.docker.*` processes.
- **Diagnosis boundary:** the latest failure is supported evidence of Docker Desktop/daemon control-plane unresponsiveness during OTP fixture retrieval, not evidence that the GHif OTP handler or PostgreSQL timed out. The artifact does not identify the lower-level Docker Desktop defect. Native XCTest, upload, transcript projection, app-restart restoration and success evidence were skipped. GHif recorded the exact evidence and ownership boundary in [Issue #433](https://github.com/mojtaba-arvin/ghif/issues/433); the harness repair belongs in the iOS repository.
- **Latest downstream exact-head update:** iOS PR [#315](https://github.com/mojtaba-arvin/ios-sim-call-recorder/pull/315) advanced to `336af39b5fc6fee18df8b5aa6d496abfc883e820`. Release Preflight [#50715312348](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50715312348) passed, but Product E2E [#50715268277](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50715268277) failed before Docker startup in two iOS fixture-helper tests: plain `Mock` objects do not implement the context-manager `__enter__` protocol. All later backend/OTP/Simulator steps were skipped. The correction is tracked in iOS #319 and was recorded in GHif #433; this is not evidence of a GHif runtime regression.
- **Current priority:** keep #433, #306 and #310 open. The iOS-owned harness must make OTP fixture retrieval robust against the Docker Compose exec/control-plane timeout, preserve secret redaction, and rerun the exact current PR head. Do not claim native acceptance until the OTP fixture is staged and native XCTest, GHif-only WAV upload, transcript projection, app restart and sanitized artifact all pass on the same exact head.
- **Independent gates:** #68 provider erasure/backup-expiry, #91 credentialed operator deployment, and optional Remote Vault/security/durability acceptance (#99/#109/#192/#193/#194) remain separate external or independent gates; they do not block the local self-hosted core.
- **Release boundary:** GHCR immutable image snapshots remain the distribution mechanism. No SemVer release, GitHub Release, production deployment, provider deletion receipt, off-host backup expiry, or store publication is claimed by this snapshot.

---

## Historical live snapshot — 2026-12-20 (superseded by the 2026-12-26 snapshot above)

This is the current execution authority as of protected `main` at `1555db2c6f7b5f84bbbe47e81e5cd4491aba202f`. Older snapshots below are retained as history and must not be used as current state.

- **Branch lifecycle:** the obsolete non-default refs have been deleted; the only current non-default ref is the temporary issue-linked branch for open documentation PR #441. After #441 merges, its branch must auto-delete and the inventory must return to protected `main` only. Gateway GH-005 [#10585](https://github.com/mojtaba-arvin/github-agent-gateway/issues/10585) deleted the stale `docs/roadmap-live-state-2026-12-20` snapshot with explicit DISCARD and post-delete 404. Gateway GH-005 [#10622](https://github.com/mojtaba-arvin/github-agent-gateway/issues/10622) deleted the superseded `docs/reconcile-roadmap-after-otp-pr435` history-only branch after confirming its sole changed path was preserved on main. Gateway GH-005 [#10625](https://github.com/mojtaba-arvin/github-agent-gateway/issues/10625) deleted `fix/allow-otp-acronym-in-commit-policy` with explicit DISCARD; its two obsolete branch-specific paths are superseded by the current OTP/`pre-OTP` allowlist and regression tests on main. All three deletions have terminal Gateway results and exact-ref 404 read-backs.
- **Latest roadmap reconciliation:** GHif PR [#439](https://github.com/mojtaba-arvin/ghif/pull/439) merged to protected main at `1555db2c6f7b5f84bbbe47e81e5cd4491aba202f`, reconciling this roadmap after OTP remediation. The implementation is GHif PR [#435](https://github.com/mojtaba-arvin/ghif/pull/435), merged at `e51dcce7bc2ecca837ee46630c2369e952e59877`; exact-head policy, bootstrap, Identity, Receipt/Cursor, Remote Vault and local product E2E workflows passed. PR #435 implements bounded OTP request deadlines and privacy-safe diagnostics. Issue #433 remains open for supported root-cause evidence and exact-source iOS Product E2E; native acceptance remains coordinated with #306/#310.
- **Core backend:** the local GHif + VoxPipe backend vertical slice remains verified by [run #50239571681](https://github.com/mojtaba-arvin/ghif/actions/runs/50239571681), including real local Faster-Whisper output, cross-owner denial, duplicate deletion reuse and local VoxPipe erasure. Sanitized evidence is [artifact #17201092675](https://github.com/mojtaba-arvin/ghif/actions/runs/50239571681/artifacts/17201092675). This is backend acceptance, not native iOS acceptance.
- **Remaining core product gate:** GHif #433 remains open for supported root-cause evidence and the exact-source iOS retest; #306/#310 remain open for native acceptance: OTP, native XCTest, GHif-only WAV upload, transcript projection through GHif, app-restart restoration and sanitized evidence. iOS PR [#315](https://github.com/mojtaba-arvin/ios-sim-call-recorder/pull/315) is at exact head `faac5f9e93cdb3112b0a1d61bc1122f21246a212`, pinning GHif runtime source `e51dcce7bc2ecca837ee46630c2369e952e59877` and immutable images from GHif publish run [#50662561446](https://github.com/mojtaba-arvin/ghif/actions/runs/50662561446); the workflow records protected main separately as `1555db2c6f7b5f84bbbe47e81e5cd4491aba202f`. Fresh exact-head Product E2E [#50664753605](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50664753605) is pending, and Release Preflight [#50664753653](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50664753653) is queued. Immediately preceding head `309a2448dffe6fb85c34acc87441da5e49dab061` passed Linux VoxPipe image build/attestation/upload, Intel Docker setup, GHif image verification and VoxPipe bundle download in E2E #50663600435; both iPhone 16 and iPhone 16 Pro XCTest suites passed in Release Preflight #50663600524. Those results are historical for the previous head only; #50663600435 was superseded by the protected-main/runtime-source metadata correction. Do not claim native acceptance until current-head Product E2E completes OTP, XCTest, upload, transcript, restart and sanitized evidence.
- **Consumer-side diagnostics:** iOS PR [#318](https://github.com/mojtaba-arvin/ios-sim-call-recorder/pull/318) adds Docker daemon/resource, MinIO, readiness and Simulator diagnostics. Its current head is not yet validated by a fresh exact-head Product E2E and Release Preflight. It is stacked on iOS PR #315; the parent must merge first after its independent review requirement, then #318 must be rebased/revalidated. Do not treat old-head workflow runs as current evidence.
- **Independent gates:** #68 provider erasure/backup-expiry and #91 credentialed operator deployment require authoritative external/operator evidence. Optional Remote Vault work remains separately gated: #99/#109 contract adapter and deletion/status acceptance; #192 trust-profile/JWKS and key lifecycle acceptance; #193 remaining operational CRY acceptance (external alert delivery, key custody/incident drill and edge-proxy redaction); #194 independent Contract #19 and production RPO/RTO/retention evidence. These do not block the local self-hosted core and must not be inferred complete from disposable CI.
- **Release boundary:** GHCR immutable image snapshots remain the distribution mechanism. No SemVer release, GitHub Release, production deployment, provider deletion receipt, off-host backup expiry, or store publication is claimed by this snapshot.

### Historical execution priority — 2026-12-20

| Priority | Issue(s) | Next verifiable outcome | Ownership / boundary |
|---|---|---|---|
| P0 | #433, #306, #310 | Re-run the exact-source iOS Product E2E and finish native XCTest, GHif-only WAV upload, transcript projection, app-restart restoration and sanitized acceptance evidence after the GHif OTP remediation in PR #435. | GHif OTP/backend diagnostics are implemented and exact-head local CI passed; native workflow/UI assertions belong to iOS. |
| P1 | #68, #91 | Obtain authoritative provider erasure/backup-expiry receipts and run real credentialed dispatch in an operator-controlled test tenant. | External/operator evidence; no code-only substitute. |
| P2 | #99, #109, #192, #193, #194 | Complete remaining independent contract, trust-profile, operational security and production durability acceptance without gating local self-hosting. | Optional Remote Vault/security/operations. |
| P2 | #1 | Keep this roadmap synchronized with exact current refs, PR heads, runs, evidence and branch inventory. | Documentation/evidence coordination. |

### Branch-lifecycle decision

Protected `main` is the sole integration target. PRs #435 and #439 are merged; all three obsolete non-default refs were deleted through Gateway GH-005 requests #10585, #10622 and #10625 with exact post-delete 404 read-backs. The only remaining work branch is the temporary issue-linked docs branch for PR #441; after merge it must auto-delete, leaving no branch retained for report/provenance purposes. Future implementation must use issue-linked branches and reviewed PRs; merge unique useful changes only after exact-head required checks pass, then remove superseded/non-useful refs only after confirming that no unique useful work or linked issue dependency remains.

---


## Historical live snapshot — 2026-12-20 (superseded by the 2026-12-26 snapshot above)

This section supersedes the earlier 2026-12-19 pre-cleanup inventory and the 2026-12-18 snapshot below. Historical sections remain audit history.

- Audit baseline: protected `main` was at `6653205fed5bf325be113ce49582271487115455`; the complete remote branch inventory contained only `main`, and there were no open pull requests.

- The documentation reconciliation PR [#415](https://github.com/mojtaba-arvin/ghif/pull/415) is merged at `ae18ed366439c3329ff5b20b131a1e8c6b2a160c`.
- The durability conformance replacement PR [#424](https://github.com/mojtaba-arvin/ghif/pull/424) is merged to protected `main` at `b40f73a3f1cbd05588d219bbde4cf28518099e7b`; exact-head policy run [#50472675576](https://github.com/mojtaba-arvin/ghif/actions/runs/50472675576) and PostgreSQL/MinIO durability run [#50472675582](https://github.com/mojtaba-arvin/ghif/actions/runs/50472675582) passed, with DUR-001..015 all PASS. The canonical matrix and workflow use the immutable Remote Vault Contract revision `16349836ffecf0a3c4af962d319d527879f52821`.
- Gateway GH-005 request [#9878](https://github.com/mojtaba-arvin/github-agent-gateway/issues/9878) retired the superseded `test/issue-194-durability-conformance-main-sync` ref at `e6a5ee61d7203e1f3273bc9470189398dcd0cca1`; the workflow was already identical to `main`, and the only unique matrix path was an obsolete Contract-pin snapshot. Gateway read-back returned 404 and the complete live branch inventory now contains only protected `main`.
- Post-cleanup live branch inventory is complete: protected `main` is the only remaining branch. No non-default branches remain.
- Gateway GH-005 confirmed deletion of `feat/ghif-profile-selects-optional-integration` at its pinned SHA through [request #9342](https://github.com/mojtaba-arvin/github-agent-gateway/issues/9342). The obsolete `packaged=false` snapshot was not merged.
- Gateway GH-005 confirmed deletion of `feat/ghif-profile-selects-shizuku` at its pinned SHA through [request #9343](https://github.com/mojtaba-arvin/github-agent-gateway/issues/9343). Its content was superseded by the canonical host profile and tests.
- Gateway GH-005 confirmed deletion of `feat/issue-384-android-capability-profile` through [request #9344](https://github.com/mojtaba-arvin/github-agent-gateway/issues/9344), with explicit `DISCARD` confirmation after inspection showed its four differing paths were obsolete or superseded: `docs/white-label/README.md`, `docs/white-label/android-capability-profile.json`, `scripts/generate_white_label_assets.py`, and `tests/test_white_label_contract.py`. The capability schema and validator were already on main; main's canonical-profile assertions are stronger. No useful unique work was lost.
- Current Android selection remains `packaged=true` with `runtimeOptInRequired=true`; the schema default remains `false`. Merged PR #414 verifies this distinction and the pinned brand-profile revision.
- Remaining product priorities are unchanged: exact-source native iOS acceptance (#306/#310/#376/#383), provider-side erasure and backup-expiry evidence (#68), operator-controlled credentialed provider acceptance (#91), and optional independent Remote Vault/security/durability acceptance (#99/#109/#192/#193/#194). Ghif #208 is complete; store-account registration, signing and submission are separate release-owner activities, not unfinished Ghif implementation. Do not misrepresent local CI as external or production acceptance.
- Latest native iOS consumer evidence: iOS PR #315 exact head `cda9c4f70f56751a40c256f03b839d25c01cb5d5` passed Release Preflight [#50515409615](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50515409615), but Product E2E [#50515409625](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50515409625) failed before the failure step could be established from available logs. A subsequent consumer run [#50520176952](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50520176952), job [live-ios-product-e2e](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50520176952/job/155884235376), proves GHif API, GHif worker, both PostgreSQL services and VoxPipe workflow worker healthy; real speech WAV generation succeeded; OTP challenge creation and fixture staging succeeded. Its failing step is native iOS Simulator product E2E, with simulator log reporting `com.apple.coreaudio.HAENDataMigrator` data migration failure. Sanitized diagnostics were uploaded as artifact `ghif-local-product-ios-e2e` (ID `17324967721`). GHif issue #383 is closed as completed because the database/API diagnostic scope passed; the remaining simulator/XCTest, upload, transcript and restart acceptance gates remain open under #306/#310/#376 and the iOS-owned workflow. Do not attribute the Simulator/CoreAudio failure to GHif.

## Historical live snapshot — 2026-12-18 (superseded by the 2026-12-26 snapshot above)

This section is the current execution authority and supersedes older status snapshots and historical checkpoints below. Historical sections are retained as audit history, not as current task state.

- Protected default branch: `main`, exact head `f61c82bc4af9c639dbc5a2a834e150a84a8f3e52`.
- Branch lifecycle: the complete remote branch inventory contains only protected `main`; there are no open pull requests. No implementation branch needs merging or deletion.
- Current-main image publication: [workflow run #50293293163](https://github.com/mojtaba-arvin/ghif/actions/runs/50293293163) completed successfully for the exact current-main SHA. This is GHCR image publication evidence, not a SemVer release, GitHub Release, production deployment, or mobile acceptance.
- Mobile identity/device API #174 is **closed and complete**. Stable API v1.0.0 and Android/iOS consumer pins are merged; production SMS credentials and activation remain deployment-owner decisions.
- Mobile telemetry #175 is **closed and complete**. Stable telemetry v1.0.0 and Android/iOS exact-version consumers are merged; production activation remains opt-in.
- Brand profile #208 is **complete and closed**, including the delegated identity decision, canonical profile, real generated Android/iOS archives with exact SHA-256 digests, and both consumer integrations. Android PR #324 and iOS PR #294 passed their real profile-driven builds and required consumer acceptance. Store-account identifier registration, signing and store submission remain separate release-owner activities; they are not open Ghif engineering work.
- Product composition #306 and cross-service E2E #310 remain open for the final native iOS acceptance path. The GHif + local VoxPipe backend E2E passed in [run #50239571681](https://github.com/mojtaba-arvin/ghif/actions/runs/50239571681), producing a real 84-character Faster-Whisper transcript and verifying cross-owner denial, duplicate deletion reuse, and local VoxPipe erasure. Sanitized evidence: [artifact #17201092675](https://github.com/mojtaba-arvin/ghif/actions/runs/50239571681/artifacts/17201092675). This is backend acceptance, not native iOS acceptance.
- Immutable GHif API/worker digest support for the native consumer (#376) is implemented and merged in [PR #377](https://github.com/mojtaba-arvin/ghif/pull/377). Keep #376 open until the exact-source iOS consumer run completes OTP, upload, transcript, restart, and sanitized-evidence assertions.
- GHif-side bounded diagnostics (#383) are implemented and merged in [PR #395](https://github.com/mojtaba-arvin/ghif/pull/395). The cross-runner failure is not yet root-caused. The iOS run [#50270700525](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50270700525) timed out during BuildKit cache export before Compose startup; it does not exercise OTP or prove a PostgreSQL failure. Earlier OTP timeouts remain separate evidence and must not be conflated with this cache-export failure.
- Remote Vault #99/#109 remains optional. Cursor AEAD and key lifecycle implementation are merged; remaining work is exact shared live-vector coverage, deletion/restart reconciliation, and independent contract acceptance. Do not block the self-hosted core or claim stable-v1 conformance.
- Security/durability #192/#193/#194 retain implementation evidence but still require independent trust-profile, complete CRY vectors/operational key and edge-proxy evidence, and independent durability/production RPO-RTO acceptance. Provider erasure and off-host backup expiry remain unproven under #68.
- Real credentialed VoxPipe dispatch #91 requires an operator-controlled deployment, owner-managed credentials, and a dedicated test tenant. Do not fabricate these inputs or treat local CI as provider acceptance.

### Remaining work and execution priority

| Priority | Issue(s) | Next verifiable outcome | Ownership / boundary |
|---|---|---|---|
| P0 | #306, #310, #376, #383 | Complete exact-source native iOS Simulator flow: healthy pinned GHif/VoxPipe stack, OTP, upload, transcript, app restart, and sanitized artifact. Diagnose the first failing service/runner event before changing timeouts. | GHif owns backend/product diagnostics; iOS owns native workflow and UI assertions. |
| P1 | #91, #68 | Run real credentialed dispatch in an operator-controlled tenant; obtain authoritative provider-erasure and backup-expiry evidence. | External/operator/provider evidence; no code-only substitute. |
| P2 | #99, #109, #192, #193, #194 | Execute the pinned Remote Vault contract vectors against the actual adapter, close deletion/cursor edge cases, and obtain independent security/durability acceptance. | Optional integration; must not gate local self-hosted recording. |
| P2 | #1 | Keep this umbrella reconciled with exact PR heads, workflow runs, external evidence, and branch inventory. | Documentation/evidence coordination. |

### Branch lifecycle decision

Only protected `main` exists remotely at this audit. No branch is to be created merely to preserve a report, and no branch deletion is pending. For future work, use an issue-linked branch and normal PR path; merge unique useful changes only after exact-head required checks pass, then allow post-merge deletion. Delete a non-mergeable or superseded branch only after confirming that no unique useful change remains and recording the evidence.


## Live execution update — 2026-12-18 (consumer build-cache timeout and image publication correlation)

- The active cross-repository consumer is iOS PR [#292](https://github.com/mojtaba-arvin/ios-sim-call-recorder/pull/292), exact head `7007eeb670688aaa8186c371e871c67df51a48cd`. GHif product E2E run [#50270700525](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50270700525) built the GHif API and worker images, then reached the 1,680-second backend-prepare deadline while exporting the GHif API BuildKit cache. The process exited 124 before backend startup.
- The sanitized artifact [#17217350843](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50270700525/artifacts/17217350843) shows bounded Docker/storage diagnostics completed and about 100 GiB free on the runner. No Compose service started, so this run did not exercise OTP, native Simulator, upload, transcript, or restart assertions. This is not a GHif compiler failure, disk-exhaustion finding, or PostgreSQL root-cause diagnosis.
- GHif's immutable API/worker digest override is already merged. To make the exact-source publication route usable through Gateway GH-001, the container publication workflow now exposes an optional `gateway_request_id` input in its run name; manual dispatch remains restricted to protected `main`. The normal push publication path and existing no-SemVer/no-GitHub-Release policy remain unchanged.
- The workflow-file change triggers the normal main image publication. Record and consume the resulting API/worker digests only after the exact run reaches success and both digests, SBOM/provenance, and attestations are read back.
- Keep GHif #376, #310, and #383 open for the cross-repository native acceptance and separate unresolved OTP failure. The new cache-export timeout occurred before startup and does not resolve or reproduce the prior OTP/PostgreSQL failure.

## Live execution update — 2026-12-18 (bounded readiness diagnostics)

PR #395 (diagnostics), PR #396 (initial roadmap refresh), and PR #397 (final local-E2E evidence correction) are merged. Their implementation/documentation branches were removed after merge. A complete live branch inventory after cleanup contains only protected `main`.

### GHif #383 — bounded readiness diagnostics and local product acceptance
- [PR #395](https://github.com/mojtaba-arvin/ghif/pull/395) merged to protected `main` as `970583c6be5f84d753f51a37824ed26646acad02`. The GHif product readiness failure collector bounds each Docker Compose log/state/port command to 15 seconds, preserves partial timeout output, continues collecting subsequent diagnostics, and redacts credential-like values.
- Exact-head Local product bootstrap run [#50239571665](https://github.com/mojtaba-arvin/ghif/actions/runs/50239571665) passed, including all 24 `scripts.tests.test_product_dev` tests and all 9 immutable-image tests. Exact-head Pull request policy gate [#50239571608](https://github.com/mojtaba-arvin/ghif/actions/runs/50239571608) passed.
- **Local product E2E now passed:** [run #50239571681](https://github.com/mojtaba-arvin/ghif/actions/runs/50239571681) reports `REAL LOCAL VOXPIPE E2E PASSED`, produced an 84-character real Faster-Whisper transcript, verified cross-owner read/delete denial and duplicate deletion reuse, and exercised local VoxPipe erasure. Sanitized acceptance artifact: [#17201092675](https://github.com/mojtaba-arvin/ghif/actions/runs/50239571681/artifacts/17201092675). The workflow then removed disposable containers, named volumes, networks and local secrets.
- iOS consumer run [#50075466063](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50075466063), artifact [#17132542959](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50075466063/artifacts/17132542959), reached the integrated stack, verified pinned GHif images/source, generated a real VoxPipe WAV and built the Simulator app/UI-test bundle, then timed out at the local GHif OTP challenge. Docker diagnostic commands also timed out; the artifact did not contain PostgreSQL log lines or establish a database root cause.
- GHif #383's diagnostics and backend local-product E2E are now verified. Keep the cross-repository native iOS acceptance issues open until a fresh exact-head iOS run passes OTP, upload, transcript, restart and sanitized-evidence assertions. The local E2E does not establish native iOS acceptance or resolve the prior iOS Runner timeout root cause.
- Latest exact-head Intel macOS consumer retry [#50240529074](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50240529074), head `157e277e3cd824f1e1a6b0086a2563a2fd3891cb`, completed with failure at the GHif OTP challenge after pinned-image verification, integrated backend startup, real VoxPipe WAV generation and native app/UI-test bundle build. The 30-second OTP HTTP response timed out; simulator assertions were skipped. Sanitized artifact [#17206478298](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50240529074/artifacts/17206478298) shows 15-second Docker Compose service-snapshot and Docker storage-summary timeouts, all container lookups missing, 91 GiB free on the runner data volume, and CoreSimulator mounts at 97–98% usage. The artifact has no PostgreSQL logs and does not establish a database recovery cause. Treat Docker Desktop/runner resource pressure as a hypothesis; capture Docker daemon health and first container health transition before changing timeouts.



## Live execution update — 2026-12-17 (post-GH-005 and mobile consumer refresh)

Protected `main` is now `13594d611c6f436929e2d8b3dfab7c660580f3c9`. The current complete branch inventory contains only protected `main`; the diagnostics implementation branch was merged and auto-deleted.

### Mobile API and local product acceptance
- **#174 is complete and closed.** Stable Mobile Client API v1.0.0, backend route/OpenAPI/fixture validation, Android stable pin #294, and iOS stable pin #286 have passed their owning-repository acceptance. Production SMS/provider credentials and activation remain separate operator decisions.
- **#376 implementation is merged** by PR #377. The GHif product bootstrap accepts immutable API/worker OCI digests, preserves source-build defaults, fails closed for partial/invalid configuration, and uses the pinned-image path without rebuilding the two GHif images.
- **GHif #383 diagnostics/readiness work is implemented and merged** by [PR #388](https://github.com/mojtaba-arvin/ghif/pull/388), merge commit `13594d611c6f436929e2d8b3dfab7c660580f3c9`. The bounded timeout path now captures all GHif/VoxPipe Compose service states and sanitized logs, including both PostgreSQL services. Its regression test checks recovery-mode diagnostics and bearer-token redaction. Exact-head policy, local product bootstrap, and real local VoxPipe speech E2E passed ([run #50058251642](https://github.com/mojtaba-arvin/ghif/actions/runs/50058251642)); the change improves actionable diagnosis but does not claim the iOS-runner database recovery root cause is fixed.
- The active cross-repository native mobile consumer is [ios-sim-call-recorder PR #293](https://github.com/mojtaba-arvin/ios-sim-call-recorder/pull/293), currently at exact head `5af0ae787496b4fc47530952973ad6ecb626773b`. It pins GHif source `4b4b9b13d1a4ace97550189857f0197619bf17de` with immutable API/worker image digests from exact-source publish run [#50003164085](https://github.com/mojtaba-arvin/ghif/actions/runs/50003164085), and VoxPipe source `ffa2c7798e06f299713cf59163dec78e08d1d48a`. Its workflow has head-specific concurrency and captures both PostgreSQL logs, container lifecycle and disk diagnostics on failure.
- Fresh exact-head Release Preflight [#50057052137](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50057052137) passed. Fresh native Intel macOS E2E [#50057047205](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/50057047205) is still running at integrated GHif/VoxPipe backend startup; the OTP, native upload, transcription, restart and sanitized-evidence assertions have not yet run. Earlier-head runs are not acceptance evidence.
- GHif issues #310, #306, #376 and #383 remain open until the exact pinned stack reaches healthy database/API states, OTP succeeds, native iOS upload/transcription/restart assertions pass, and sanitized evidence is verified. #383's diagnostic implementation is merged; the cross-runner root cause remains to be reproduced and fixed.
- Do not claim production deployment, external provider credentials, provider-side erasure, off-host backup expiry, App Store publication, or production RPO/RTO from this local CI.

## Live audit correction — 2026-12-17 (post-PR #377)

Protected `main` is now `4b4b9b13d1a4ace97550189857f0197619bf17de`. This correction supersedes the earlier 2026-12-17 snapshot immediately below.

### Completed
- **Issue #376 / PR #377 merged:** GHif now accepts both immutable API and worker image digests for the local product stack while retaining the default source-build path. The pinned-image path explicitly builds all six VoxPipe services from the sibling checkout before starting the complete stack with `--no-build`.
- PR #377 merged at `f49d0ba51bc22bce063d8a4540486f4c14ad1d77`; its exact head `499a1ca3e91976f8cdd9fba183deb94734cdd0ef` passed the policy, local-product E2E, local-product bootstrap, Product Compose Contract, and closed-PR cancellation workflows. The aggregate `Pull request policy gate` status is successful.
- The follow-up protected-main commit `4b4b9b13d1a4ace97550189857f0197619bf17de` also has successful container-image publication and pending-work-index refresh runs.

### Branch lifecycle
- Complete branch inventory pagination: **2 refs** — protected `main` and `fix/ci-duplicate-validation-runs`; no open PRs.
- The non-default branch head is `f9ef838b4066981af9214cd5800c46731ffa7e55`. Its PR #371 was closed without merge and explicitly superseded by PR #373. Its useful changes are integrated by PR #373 at `966d61853aa6d08c02ec803f9fb04b12614e0fef`; no unique work remains.
- Gateway request #7721 was rejected during request validation because it omitted the required GH-005 batch-authorization reference and its digest. No branch deletion occurred. A replacement authorization must bind the current default SHA and acknowledge GitHub's non-atomic compare-and-delete limitation; do not use direct ref deletion.

### Remaining work
- **#376 / #310:** the GHif-side immutable-image support is merged. The remaining acceptance is cross-repository: the iOS simulator workflow must publish/consume API and worker digests built from its exact pinned GHif source SHA, complete native simulator assertions, and upload sanitized evidence. Keep both issues open until that exact end-to-end evidence exists.
- **#306:** retain open until the integrated local product composition and operational documentation are fully verified across the remaining native acceptance path.
- External/provider and Remote Vault gates (#68, #91, #99/#109, #192/#193/#194) remain independently scoped; do not claim production/provider acceptance from local CI.

**Evidence boundary:** image publication and successful GHif workflows do not establish native iOS simulator acceptance, production deployment, provider-side erasure, off-host backup expiry, or production RPO/RTO.


## Live audit correction — 2026-12-17

This section supersedes earlier live-state snapshots below. Protected `main` at this audit is `966d61853aa6d08c02ec803f9fb04b12614e0fef`.

### Completed

- **Issue #372 / PR #373 merged:** the pull-request workflow now separates fast bootstrap validation from the real local VoxPipe E2E, scopes expensive jobs to relevant changes, safely cancels superseded/closed-PR runs, and publishes the required policy check. The PR branch was synchronized with protected `main` before merge.
- The superseded `fix/ci-duplicate-validation-runs` branch has no remaining unique work. Its changes are included in merged PR #373; a guarded Gateway deletion request is open as Gateway request #7721. Gateway request processing is tracked by Gateway issue #7673, so the branch is not deleted directly.

### In progress

- **Issue #376 / PR #377:** GHif-side support for immutable API and worker image digests. The default local source-build path remains unchanged; the pinned-image path requires both immutable digests and uses `--no-build`. Unit/Compose contract checks and container documentation are included.
- **Issue #306:** complete the locally runnable GHif + VoxPipe product composition.
- **Issue #310:** prove the full GHif-to-VoxPipe workflow and recovery, including native iOS simulator assertions and sanitized evidence.

### Remaining roadmap gates

| Issue | Remaining outcome |
|---|---|
| #376 | Merge the GHif-side image override, publish API/worker images from the exact GHif source SHA used by the iOS workflow, update the iOS workflow to consume those digests, and pass native simulator/evidence checks. Keep open until the cross-repository run succeeds. |
| #306 | Complete and verify the self-contained local product stack and its operational documentation. |
| #310 | Pass the complete product E2E and recovery path; do not infer completion from successful image publication or Compose configuration alone. |
| #68 | Establish provider-side retention and deletion guarantees for audio and transcript data. |
| #91 | Verify credentialed VoxPipe dispatch in an operator-controlled deployment. |
| #99 / #109 | Complete the opt-in public v1 contract API adapter and its deletion-status, pagination, and error projections. |
| #192 / #193 / #194 | Complete Remote Vault identity alignment, keyed deletion-receipt digests, and durable upload recovery across process restarts. |
| #287 | Finish the pending-work bootstrap state. |

**Release/evidence rule:** successful GHCR publication proves only that the exact source revision produced the referenced images. It does not prove the iOS simulator workflow passed. Do not close #376 or #310 until the updated iOS workflow consumes the matching digests, completes the native simulator assertions, and uploads sanitized evidence.



## Live audit correction — 2026-12-16 (local product, erasure and native acceptance)

Protected `main` is `69040337932ed03c3c9a0d14cb58d002dbd10b60`, merged from exact tested PR #359 head `3a0a8c8478726f98bb1e63716ec5ad0183f0da21`.

### Local GHif + VoxPipe product acceptance — backend complete

- [GHif PR #359](https://github.com/mojtaba-arvin/ghif/pull/359) merged as `69040337932ed03c3c9a0d14cb58d002dbd10b60`. All six exact-head required workflows passed: policy, Go/race, Compose, container images, Identity, Receipt/Cursor and Remote Vault live conformance.
- The real local GHif + VoxPipe E2E passed on the exact PR head in [run #49742516715](https://github.com/mojtaba-arvin/ghif/actions/runs/49742516715). It produced a real local Faster-Whisper transcript; verified independent Ghif account/VoxPipe tenant IDs; proved cross-account and cross-tenant result/erasure-receipt denial; exercised an accepted VoxPipe create whose response was dropped, a retryable 503, bounded retry (5/5), stable idempotency key and two upstream create calls resolving to one session; and proved idempotent upload/session/part/finalize retries plus durable dispatch across worker restart.
- The same E2E proved duplicate deletion reuses one durable operation and the recording remains `deletion_pending` until GHif media cleanup and local VoxPipe erasure are both verified. Sanitized evidence was uploaded as [artifact #16973417111](https://github.com/mojtaba-arvin/ghif/actions/runs/49742516715/artifacts/16973417111); disposable containers, databases, volumes and local secrets were removed.
- GHif #307 (product Compose), #309 (disposable identity/tenant bootstrap), #311 (quickstart), #308 (VoxPipe worker integration) and #346 (local erasure orchestration) are closed as completed. GHif #310 remains open only until the native iOS Simulator E2E passes and publishes sanitized evidence. Backend acceptance criteria for #310 are now evidenced by run #49742516715.
- Android native E2E is implemented and merged in [Android PR #307](https://github.com/mojtaba-arvin/android-sim-call-recorder/pull/307); its exact-head emulator product E2E passed in [run #49611417152](https://github.com/mojtaba-arvin/android-sim-call-recorder/actions/runs/49611417152), with artifact #16913133888. Android #243 remains open for its independent production brand-profile/asset and optional capability gates; app-layer E2E does not claim physical SIM capture.
- iOS native E2E is implemented in [iOS PR #290](https://github.com/mojtaba-arvin/ios-sim-call-recorder/pull/290). The current live Simulator workflow [run #49742793827](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/49742793827) is running against the integrated local backend; Release Preflight [run #49742818478](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/49742818478) has completed policy, Swift, backend, Terraform and audio-analyzer jobs successfully while simulator XCTest jobs are running. Keep iOS #248, PR #290, GHif #310 and this epic open until live Simulator assertions and sanitized evidence pass.
- GHif #306 remains open until iOS native acceptance completes. The only non-main branch is `docs/issue-306-roadmap-refresh`, which carries this documentation-only PR #367; after its merge, only protected `main` should remain.

### Mobile telemetry (#175) — completed

- Stable telemetry contract v1.0.0 is published by PR #337 at immutable source commit `80f78050beb83106b81dbf93b3643e326742db3c`.
- Android exact-version consumer pin/conformance is merged in [Android PR #312](https://github.com/mojtaba-arvin/android-sim-call-recorder/pull/312); iOS exact-version consumer pin/conformance is merged in [iOS PR #291](https://github.com/mojtaba-arvin/ios-sim-call-recorder/pull/291).
- Disposable local Compose deployment qualification passed on [run #49718962424](https://github.com/mojtaba-arvin/ghif/actions/runs/49718962424). Production telemetry remains opt-in and disabled unless an operator explicitly configures a deployment-managed key. Store-reported installs and APNs/FCM delivery receipts remain separate data sources.
- GHif #175 is closed as completed.

### White-label brand profile (#208) — complete; both mobile consumers verified

- The product owner delegated the identity decision on 2026-12-16. The selected name, positioning, tagline, palette, mark direction and candidate platform namespaces are recorded in [BRAND_DECISION.md](white-label/BRAND_DECISION.md).
- The reviewed vector source is [ghif-mark.svg](../assets/brand/ghif-mark.svg). The deterministic Pillow generator creates Android adaptive/density launcher resources, the iOS 1024px app icon catalog, reproducible ZIP archives and the canonical profile with exact-byte SHA-256 digests.
- Profile revision `2026.12.1`, profile and both immutable archives are published together in Ghif commit [`4eb74d58a70a7996153b8bffe8316c5f9430c0a7`](https://github.com/mojtaba-arvin/ghif/commit/4eb74d58a70a7996153b8bffe8316c5f9430c0a7). The post-merge generator/contract workflow [#49770541678](https://github.com/mojtaba-arvin/ghif/actions/runs/49770541678) passed with no generated-file drift.
- Android profile/archive ingestion is merged in [Android PR #268](https://github.com/mojtaba-arvin/android-sim-call-recorder/pull/268); the real profile-driven Ghif debug build and CI integration are merged in [Android PR #324](https://github.com/mojtaba-arvin/android-sim-call-recorder/pull/324). Exact profile build, Compose API 24/26/35 and native Android local product E2E passed in runs [#49771715534](https://github.com/mojtaba-arvin/android-sim-call-recorder/actions/runs/49771715534) and [#49771715296](https://github.com/mojtaba-arvin/android-sim-call-recorder/actions/runs/49771715296).
- iOS profile/archive ingestion is merged in [iOS PR #273](https://github.com/mojtaba-arvin/ios-sim-call-recorder/pull/273); the real profile-driven simulator build and Release Preflight integration are merged in [iOS PR #294](https://github.com/mojtaba-arvin/ios-sim-call-recorder/pull/294). Exact profile build and XCTest on iPhone 16 and iPhone 16 Pro passed in run [#49771861973](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/49771861973).
- Candidate IDs are not claimed to be registered or store-ready. Google Play / Apple Developer identifier registration, signing and store submission remain external release-owner checks. Identity/device, telemetry, push and Remote Vault stay disabled by default and cannot gate standalone recording.
- Shared mobile brand profile/asset acceptance is complete; Ghif #208 is closed. The separate post-merge iOS Release Preflight run may be used for additional confirmation, not as an unresolved implementation dependency.

### Independent provider, backup and security gates

- GHif #91 remains the operator-controlled credentialed external VoxPipe dispatch/retrieval/restart/revocation acceptance. Local CI does not claim this.
- GHif #68 remains the evidence boundary for provider-side retention/deletion, backup expiry and legal holds. Local VoxPipe erasure is not provider or historical-backup erasure.
- Remote Vault/security gates #99, #109 and #192–#194 remain separate contract/operational acceptance work. Do not let optional Remote Vault work block the local self-hosted recording path or claim stable-v1 acceptance without the complete shared live-vector suites.
- Push token registration/lifecycle is implemented in Ghif PRs #356/#357 and merged in #363; provider delivery and authoritative APNs/FCM receipts remain optional operator-managed capability, not implied by token registration.

### Branch lifecycle

- PR #359 merged after exact-head validation; its product branch was automatically removed. The sole active non-main ref is `docs/issue-306-roadmap-refresh` for this documentation-only PR #367; no product implementation branches remain.
- Two superseded local-erasure/VoxPipe-erasure predecessor branches were deleted through SHA-guarded GH-005 operations after their unique paths were compared against the replacement implementation in PR #359.
- Do not retain obsolete branches or archive/provenance them by default. Keep a branch only while it carries active, not-yet-integrated work.


---


## Live audit correction — 2026-12-15 (GHif local product composition)

Protected `main` is `d8c84e696a98f2408f2be195c970dc1a7b4e100c` after GHif PR #344 merged from exact tested head `e049fe85ec1de940d8ead7aa4084b15cd9c478d7`.

- PR [#344](https://github.com/mojtaba-arvin/ghif/pull/344) delivers the GHif-owned product Compose stack, loopback-only GHif API exposure, private VoxPipe service network, disposable local identity/tenant bootstrap, local-only OTP reader, one-command developer quickstart, and real local VoxPipe speech integration.
- Exact-head CI passed: Pull request policy gate, Go tests, Compose E2E, container images, documentation, branch/commit policy, local bootstrap, real local VoxPipe speech E2E, identity conformance, receipt/cursor vectors, IDN vectors, and Kotlin/Swift adapter conformance. The real speech E2E produced a non-empty local Faster-Whisper transcript and verified separate GHif/VoxPipe databases, durable dispatch, upload/finalize idempotency, worker/API restart recovery, cross-owner denial, and deleted-recording result invalidation.
- The merged `main` Git tree is identical to the tested PR tree. GHif #307 (product Compose), #309 (local test identity), and #311 (developer quickstart) are closed as completed. PR #345 was closed unmerged; its quickstart docs and CLI behavior are included in PR #344, while its earlier versions of the product scripts/tests are superseded by the merged versions.
- Keep GHif #308 and #310 open for the explicit ambiguous-create acceptance case: VoxPipe accepts `POST /v1/ingestions` but its response is lost, then GHif retries/reconciles with the same idempotency key and proves exactly one ingestion/job exists. Current tests prove upload-failure retry and restart recovery, but not this accepted-create/lost-response boundary.
- GHif #346 remains open for durable GHif-owned orchestration of VoxPipe's tenant-scoped local erasure API. User-facing result invalidation is verified; provider-side local erasure and historical backup expiry are not claimed complete.
- Native mobile acceptance remains separate: Android #243 and iOS #248 are open; their current integration PRs must validate against this merged GHif `main` and preserve the GHif-only client boundary. Android PR #307 now pins GHif commit `d8c84e696a98f2408f2be195c970dc1a7b4e100c` and its native Emulator E2E is rerunning. iOS PR #290 now pins the same GHif commit and sanitizes temporary xcodebuild/Docker logs before artifact upload; its prior run failed before Simulator build because the Linux/amd64 Go 1.26.12 compiler crashed inside Docker Desktop on macOS 15 Intel. That external builder issue is tracked in [VoxPipe #481](https://github.com/mojtaba-arvin/voxpipe/issues/481), separate from the security update in VoxPipe #479. The product epic #306 remains open until the ambiguous-create recovery proof, local erasure orchestration, and native Android/iOS end-to-end gates pass.

### Branch-lifecycle reconciliation after PR #344

- `fix/issue-310-product-stack` was removed automatically after its PR merged.
- `feat/issue-311-product-quickstart` remains at `4c4d5285ce3378e320c97b4658646e1d41527f75`; no open PR references it and all its unique quickstart content is represented in `main`. The quickstart guide, README, CLI and identity changes are blob-identical; its older product scripts/workflow/tests are superseded by the tested merged versions. All Actions runs for the branch are terminal and the branch is unprotected.
- Retiring that final branch uses Gateway GH-005, whose compare-and-delete is not atomic. Do not delete it until the owner confirms the exact ref/SHA and acknowledges the race window.


## Live audit correction — 2026-12-14 (stable telemetry replacement)

Protected `main` is `9568f4fa974b25bc5c6beeae5ea237640332afca` after documentation refresh PR #292; the latest container publication source remains `ec8f76372c730d4985865833eaadb799a7455bf6`. PR #290 receipt-binding results and immutable release evidence are recorded immediately below and in [RELEASE_POLICY.md](operations/RELEASE_POLICY.md).

- Stable auth/device API `1.0.0` is published by PR #291 at immutable contract source commit `bd7773158754db477eca896da1f47b0eb8ffbf02`. Android adapter/fixtures (#264/#271) and iOS adapter (#278) are merged. Android stable fixture pin update is merged in PR #294; iOS stable package pin update remains pending in PR #285.
- Stable telemetry `1.0.0` is proposed in Draft PR #295 from a fresh branch based on current `main`, carrying the telemetry contract/runtime policy, validator and deterministic tests without replaying the old auth candidate. Protected `main` remains on telemetry draft `1.0.0-draft.1`. Promotion is gated on Android Ghif-only consent/account settings and lifecycle wiring (including logout/account-switch clearing and recording non-blocking proof), iOS exact-version consumer conformance after PR #284, both consumer checks and validated deployment configuration.
- Android bounded queue/authenticated sender PR #280 and iOS bounded queue/authenticated sender PR #281 are merged; both pass their draft-contract consumer tests and remain manual/opt-in, isolated from recording/import. Stable telemetry client pins follow publication. Store installs and provider-receipted APNs/FCM delivery remain separate.
- Old Draft PR #273 is superseded by canonical Draft PR #295; it remains stacked on superseded auth PR #269. Close #273 and #269 only after PR #295's dependency gates pass and it is promoted, then remove their obsolete heads through GH-005. The earlier failed replacement branches `docs/issue-175-telemetry-contract-stable-promotion`, `docs/issue-175-stable-telemetry-contract` and `docs/issue-175-stable-telemetry-contract-v2` are redundant and must be removed after their content is confirmed in PR #295.
- No production telemetry activation, app-store release, APNs/FCM delivery, or native SIM-call recording is claimed.

## Live audit correction — 2026-12-14 (post-PR #290 and stable auth publication)

Protected `main` is `ec8f76372c730d4985865833eaadb799a7455bf6`.

Receipt security:
- PR #290 merged from exact head `e7af1b0fc52e8c65cef7896064affd4503d4d069` at merge commit `ec8f76372c730d4985865833eaadb799a7455bf6`.
- Exact-head policy, Go/race/integration, Compose, multi-architecture container validation and live Kotlin/Swift adapter checks all passed.
- The receipt ownership implementation serializes the same raw receipt across concurrent requests with a transaction-scoped advisory lock derived from a transient SHA-256 lock key. Cross-subject reuse is rejected before tombstone/account mutation. Sequential and concurrent tests prove one operation and one tombstone only.
- This adds CRY-005 evidence; the complete CRY-001..016 matrix, operational key custody/retirement/compromise drills, log-redaction review, external alert delivery/runbooks and production acceptance remain open. Keep #193 open.

Mobile consumers:
- Stable auth/device API `1.0.0` is published in PR #291 at immutable contract source commit `bd7773158754db477eca896da1f47b0eb8ffbf02`.
- Android adapter/fixtures (#264/#271) and iOS adapter (#278) are merged. Android stable fixture pin update is merged in PR #294; iOS stable package pin update remains pending in PR #285.
- Telemetry remains draft `1.0.0-draft.1`. Android bounded queue/batch sender #280 and iOS authenticated sender #281 are merged; both remain manual/opt-in and isolated from recording/import. Stable telemetry candidate PR #273 remains Draft and is stacked on superseded PR #269.
- PR #269 is superseded by merged PR #291 and should be closed/deleted after #273 is moved to an independent branch. Do not merge the stale #269 branch or rewrite its history. PR #273 must be rebuilt from current `main` with telemetry-only changes before stable promotion.
- No production SMS, APNs/FCM delivery or production telemetry activation is claimed.

Latest container publication:
- Run [#49269453690](https://github.com/mojtaba-arvin/ghif/actions/runs/49269453690) published API `sha256:3910b07c9a92cb9b5f53bb239a91a4970c10b66f29c47732134cfc293df718a9` and worker `sha256:f152cec60de9275652c60de35799af4f4c7915319d32f16f3885ffa170f69cff` from source `ec8f76372c730d4985865833eaadb799a7455bf6`. GitHub build attestations: [API #80927175](https://github.com/mojtaba-arvin/ghif/attestations/80927175), [worker #80927326](https://github.com/mojtaba-arvin/ghif/attestations/80927326). Both are multi-architecture with SBOM/provenance; no SemVer tag or GitHub Release was created.

Live branch inventory at this reconciliation:
- Protected `main`: `ec8f76372c730d4985865833eaadb799a7455bf6`.
- `feat/issue-174-publish-mobile-api-v1`: `a6433125fbe154d967eac8face589db464732732`, superseded Draft PR #269.
- `feat/issue-175-telemetry-contract-v1-candidate`: `fa29a0bf517b13775c965a49e1d6e7bb657179e4`, Draft PR #273 stacked on #269.
- `docs/issue-193-record-post-290-release-evidence`: active documentation PR branch.
- No unrelated orphan refs are present. Delete the two superseded candidate branches only after the telemetry replacement PR is established and retargeted.

## Live audit correction — 2026-12-14 (post-PR #290)

Protected `main` is now `ec8f76372c730d4985865833eaadb799a7455bf6`.

Receipt-security progress:
- PR #290 merged at `ec8f76372c730d4985865833eaadb799a7455bf6` from exact head `e7af1b0fc52e8c65cef7896064affd4503d4d069`.
- The exact-head policy gate, Go tests/race/integration, Compose end-to-end, multi-architecture container build and live Kotlin/Swift adapter checks all passed.
- The implementation serializes receipt ownership with a transaction-scoped advisory lock derived from a transient SHA-256 lock key; cross-subject reuse is rejected before tombstone or account-state mutation. Sequential and concurrent integration tests prove only one operation and one tombstone are created.
- This adds CRY-005 cross-subject/operation binding evidence. It does not close the full CRY-001..016 matrix, key custody/retirement/compromise drills, log-redaction review, external alert delivery/runbooks or production acceptance. Keep #193 open.

Mobile contract status:
- Stable auth/device API `1.0.0` is published by PR #291 at immutable contract source commit `bd7773158754db477eca896da1f47b0eb8ffbf02`.
- Android auth/device adapter and shared fixture conformance are merged (#264/#271); stable fixture pin update is pending Android PR #294. iOS adapter #278 is merged; stable package pin update is pending iOS PR #285.
- Telemetry remains draft `1.0.0-draft.1`. Android bounded queue/batch sender PR #280 and iOS authenticated sender PR #281 are merged. Both remain manual/opt-in and isolated from recording/import. Stable telemetry candidate PR #273 remains Draft.
- The old stable auth candidate PR #269 is superseded by merged PR #291. PR #273 remains stacked on the old #269 branch; it must be rebased/replaced before stable telemetry promotion. No production SMS, APNs/FCM delivery or telemetry activation is claimed.

Latest container publication:
- Post-merge publication run [#49269453690](https://github.com/mojtaba-arvin/ghif/actions/runs/49269453690) succeeded for source `ec8f76372c730d4985865833eaadb799a7455bf6`.
- API digest: `sha256:3910b07c9a92cb9b5f53bb239a91a4970c10b66f29c47732134cfc293df718a9`; worker digest: `sha256:f152cec60de9275652c60de35799af4f4c7915319d32f16f3885ffa170f69cff`.
- GitHub build attestations: [API #80927175](https://github.com/mojtaba-arvin/ghif/attestations/80927175), [worker #80927326](https://github.com/mojtaba-arvin/ghif/attestations/80927326). Both images are multi-architecture with SBOM/provenance. No SemVer tag or GitHub Release was created; deploy by immutable digest.

## Live audit correction — 2026-12-14 (mobile consumer reconciliation)

Protected `main` at this branch's base is `922cf3b535841f43e48f6b4b2ed5975a0e883c3c`, after receipt-security PR #288 and evidence-refresh PR #289. The receipt-security implementation and image/attestation evidence are recorded in the preceding audit section and [RELEASE_POLICY.md](operations/RELEASE_POLICY.md).

Mobile auth/device consumer acceptance has advanced:
- Android's isolated draft adapter is merged in Android PR #264; shared deterministic contract fixtures and route/error checks are merged in Android PR #271.
- iOS's OTP/session/device adapter is merged in iOS PR #278.
- Both clients currently consume `1.0.0-draft.1`; stable client pin updates follow server contract publication. Neither adapter is enabled by default, and real SMS delivery remains a separate operator-owned deployment gate.
- The previous stable API candidate PR #269 is diverged and its Gateway GH-020 update request #5753 was rejected due to merge conflicts. Its useful contract/runtime changes are being reconciled on this fresh branch from current `main` as PR #291; do not merge the stale #269 branch or rewrite its history.

Mobile telemetry consumer acceptance has also advanced:
- Android's bounded account-linked queue and authenticated batch sender are merged in Android PR #280.
- iOS's bounded queue and authenticated batch sender are merged in iOS PR #281 at `9cb6af22b34002cda1fe245a0fb352130be727cc`; exact-head Release Preflight #49256102581 passed after rerunning the cancelled iPhone 16 Pro simulator job.
- Both senders remain manual/opt-in and isolated from recording/import. Stable telemetry candidate PR #273 remains Draft; store-install attribution and APNs/FCM delivery receipts remain separate authoritative-source gates.

Receipt security follow-up: PR #290 adds a transaction-scoped receipt-ownership lock and cross-subject reuse rejection, including a concurrent two-subject regression. It remains open pending exact-head Go/race/Compose/container and live adapter checks. This closes no additional CRY vector until merged and verified.

## Live audit correction — 2026-12-14

Protected `main` is now `8754fbec7888ae796a533585074609028f61b28e` after receipt-canonicalization PR #288. PR #288 merged from exact head `29bfb09015f5f0881a58357dade2789242b81aba`; it adds strict base64url receipt rejection vectors, uniform invalid/unknown receipt status behavior, replay/request rejection, and no-operation side-effect assertions. Exact-head policy run [#49262575878](https://github.com/mojtaba-arvin/ghif/actions/runs/49262575878) passed Go/race/integration, Compose, multi-architecture container images, branch/commit policy and the aggregate gate. Live Kotlin/Swift adapter run [#49262575992](https://github.com/mojtaba-arvin/ghif/actions/runs/49262575992) passed. This closes only the CRY-002/CRY-003 test slice; CRY-001..016, operational key ownership/retirement, log-redaction, external alerting and production acceptance remain open.

The post-merge publication run [#49263525945](https://github.com/mojtaba-arvin/ghif/actions/runs/49263525945) passed for source `8754fbec7888ae796a533585074609028f61b28e`. API image digest: `sha256:f15f339773ea699ee55c39f6f55d6a592c1d592a998051f65e0ae5b3aed7d5d3`; worker image digest: `sha256:eec462ae05bcbf71c038aa4c2c11475a92d73c86f415d3641ff5a0056f66d840`. GitHub build attestations: [API #80910854](https://github.com/mojtaba-arvin/ghif/attestations/80910854), [worker #80911007](https://github.com/mojtaba-arvin/ghif/attestations/80911007). Both images are multi-architecture with SBOM/provenance. No SemVer product tag or GitHub Release was created; deploy by immutable digest.

Branch lifecycle reconciliation: Gateway GH-005 [#5713](https://github.com/mojtaba-arvin/github-agent-gateway/issues/5713) deleted `docs/issue-192-jwt-algorithm-audit` at its expected SHA; line-level read-back confirmed the roadmap snapshot was identical to current main and the only release-policy difference was an obsolete workflow-trigger sentence. Gateway GH-005 [#5714](https://github.com/mojtaba-arvin/github-agent-gateway/issues/5714) deleted `work/issue-193-execution`; its older invalid-receipt/no-operation test is superseded by the stronger test merged in #288. Neither deletion created an archive tag. PR #288's source branch auto-deleted after merge. The live branch inventory after these operations is protected `main` plus the two active Draft candidates for #174/#175; no unrelated orphan branch remains.

Cross-platform consumer progress: Android PR #290 merged at `0c9efb01484438e93ab2a742b02f21752290b2b2`, with exact-head CI [#49261997204](https://github.com/mojtaba-arvin/android-sim-call-recorder/actions/runs/49261997204) passing SDK/app tests, lint, packaging and emulator API 24/26/35. Android auth/device and telemetry adapters remain optional and disabled by default. iOS auth/device PR #278 is merged; iOS telemetry sender PR #281 is still awaiting a successful rerun of its cancelled iPhone 16 Pro simulator job. Keep stable API PR #269 and telemetry PR #273 as Draft candidates until their respective client compatibility/acceptance gates pass; no production activation is implied.

## Live audit correction — 2026-12-13

Audit snapshot: protected `main` is `46ae769c1adc4989aa5a2ab1fc2166f219ce3b06` after JWT algorithm-rejection PR #278. PR #276 merged the configured-key-set identity authorization matrix and PR #278 added missing-kid, HS256, alg=none and duplicate Authorization-header rejection; runtime implementation remains from PR #264. Exact-head policy runs [#49140356349](https://github.com/mojtaba-arvin/ghif/actions/runs/49140356349) and [#49142399048](https://github.com/mojtaba-arvin/ghif/actions/runs/49142399048), plus live Kotlin/Swift adapter runs [#49140356365](https://github.com/mojtaba-arvin/ghif/actions/runs/49140356365) and [#49142399039](https://github.com/mojtaba-arvin/ghif/actions/runs/49142399039), passed; the live runs used four disposable identities and the pinned Remote Vault Contract adapter suite. Latest multi-architecture API/worker publication run [#49142765316](https://github.com/mojtaba-arvin/ghif/actions/runs/49142765316) passed. API digest: `sha256:f62605c33814dc0ac039a26ecf33e15c50657b25b98d19206fe3a3ad42d695cc`; worker digest: `sha256:02e192a69d56086c7794fa7db283b3b70a74db19c08d035507cc322d08150454`. GitHub attestations: [API #80622793](https://github.com/mojtaba-arvin/ghif/attestations/80622793), [worker #80622845](https://github.com/mojtaba-arvin/ghif/attestations/80622845). No GitHub Release or SemVer product tag is published; archive tags for superseded branches are provenance only, not releases. [The release policy](operations/RELEASE_POLICY.md) records the unreleased GHCR `main`/full-SHA channel; SemVer OCI tags are available only after an explicit `v*` tag and reviewed version decision.

## Historical Remote Vault gate progress — 2026-12-13

- **Source and contract pin:** Ghif protected `main` is `46ae769c1adc4989aa5a2ab1fc2166f219ce3b06`. The normative Remote Vault Contract pin used by runs #49142399048 and #49142399039 is `0196238a28618921baedaaf25dca95603cdf7b7f` (`1.0.0-draft.7`). Current Remote Vault Contract `main` is `d343e035ced757316ab7543bd8615744d4e16d6a` after evidence-only PR #138; that documentation update does not change the pinned normative API, vectors or adapter sources. The current Ghif main tree is the exact tested tree for the evidence runs below.
- **Identity (#192 / Contract #18):** PRs #276/#278 merged the HTTP identity and JWT rejection matrices. Go/race/Compose run [#49142399048](https://github.com/mojtaba-arvin/ghif/actions/runs/49142399048) passed; live Kotlin/Swift adapter run [#49142399039](https://github.com/mojtaba-arvin/ghif/actions/runs/49142399039) passed 50/50 each. Local-keyset trust-model acceptance, full IDN-001..014 evidence and production issuer/key-retirement acceptance remain open.
- **Durability (#194 / Contract #19):** DUR-001..015 now pass in the disposable PostgreSQL+MinIO integration profile in exact-main-tree Go/race/Compose run [#49142399048](https://github.com/mojtaba-arvin/ghif/actions/runs/49142399048). Vector-to-test mapping and pinned image digests are recorded in Remote Vault Contract #19 and its production gate ledger. Production storage guarantees, measured RPO/RTO, provider erasure and off-host backup expiry remain open; the disposable matrix is not production certification.
- **Receipt security (#193 / Contract #20):** CRY-001..016, adaptive/per-network/global limits, operational key ownership/retirement and alert/runbook acceptance remain open.
- **Provider/backup operations (#68 / Contract #21):** provider-side erasure receipts, off-host backup expiry, legal-hold proof and production incident/recovery ownership remain open. No stable Remote Vault v1 or production acceptance is claimed.

Branch and PR reconciliation (completed 2026-12-13): after this temporary documentation PR #280 merges and its branch is auto-deleted, full branch pagination returns exactly protected `main` plus `feat/issue-174-publish-mobile-api-v1` (Draft PR #269) and `feat/issue-175-telemetry-contract-v1-candidate` (Draft PR #273). The active product-candidate PR inventory contains only #269 and #273; #280 is this temporary documentation-only audit. PR #276 merged the identity authorization matrix at `587e0a4b39143d4ed99a2139991e4782762e6b2f`, and PR #278 merged JWT algorithm-rejection coverage at `46ae769c1adc4989aa5a2ab1fc2166f219ce3b06`; both head branches auto-deleted. Parent branch `test/remote-vault-identity-matrix` was deleted through Gateway GH-005 #5175, and parent branch `test/issue-192-jwt-algorithm-matrix` was deleted through GH-005 #5188 after its exact file blob was confirmed on main. PR #278's branch was updated from main through GH-020 #5184 with an expected-head guard and no force-push. Superseded PR #272 was closed for commit-message policy failure; its exact head was preserved by archive tag `archive/issue-175/feat-issue-175-publish-mobile-telemetry-v1-2026-12-13-v3` and the branch deleted through GH-005 #5163. Duplicate PR #274 was closed and its branch deleted through GH-005 #5148 after its candidate content was consolidated into #273. The earlier stale PR #267 branch was deleted through GH-005 #5120. All deletions used expected-SHA guards; no protected default-branch history was rewritten and no required check was bypassed.

| Former branch | Exact head SHA | PR / outcome |
|---|---|---|
| `feat/issue-175-telemetry-kpi-reporting` | `f203bd5441223772cb7fef54fd68f1ab20a4a936` | #255 closed; GH-005 deleted with explicit discard of superseded KPI/config/test snapshots. |
| `feat/issue-175-telemetry-kpi-reporting-clean` | `2c79e949ac46292da58263204b68f818dcc3b861` | #257 closed; GH-005 discarded obsolete timestamp SQL, older fixtures and stale docs. |
| `feat/issue-175-telemetry-kpi-reporting-final` | `889fd3c9c5fb21c5b7d27954d82d080c21388372` | #258 closed; GH-005 discarded superseded SQL, fixtures and stale docs. |
| `feat/issue-175-telemetry-kpi-reporting-ready` | `990feab754596488ce8c3f6002e0e4ed501d6b0e` | #260 closed; GH-005 discarded stale documentation and the superseded HTTP fixture revision; all desired implementation is in main. |
| `docs/issue-175-telemetry-status` | `508d84fa01282e334cd44f1811d513d4082122b2` | #262 closed; GH-005 deleted because its docs were superseded by #263. |
| `feat/issue-175-telemetry-kpi-mergeable` | `066c97e44fb939168daeba2aaccb877cc0edbaae` | Auto-deleted after merged PR #261. |
| `docs/issue-175-telemetry-status-refresh` | `be5b11b3a787e9d5f03d4e8bc9da9a817c7c66d3` | Auto-deleted after merged PR #263. |
| `test/issue-175-telemetry-outage-isolation` | `4108002b36bc077af63adb7dd77d8ed8f5d21be4` | Auto-deleted after merged PR #264. |
| `docs/issue-175-telemetry-status-final` | `737e8165098c4694b4929e614b9b234fdaeecf8d` | Auto-deleted after merged PR #265. |
| `docs/issue-1-refresh-readme-status` | `e4f12eb44a85cb4593711d5a6a0cce06e7b4bdae` | PR #267 closed as superseded by #268; GH-005 request #5120 deleted the history-only ref without discarding unique content. |
| `feat/issue-175-publish-mobile-telemetry-v1` | `e65831a886018e8c60fc3c984d8e5c1d5d71b1a8` | PR #272 closed for commit-message policy failure; archive tag v3 preserved the exact head; GH-005 #5163 deleted the ref after consolidation into #273. |
| `docs/issue-175-telemetry-v1-candidate` | `2d3934faea867595fd11057717865bbadac4c9a5` | PR #274 closed as duplicate; GH-005 #5148 deleted the ref after its candidate content was consolidated into #273. |
| `test/issue-192-remote-vault-identity-matrix` | `1e29dde384bc6c3256b5d2a3c21224a06fdf4828` | PR #276 merged at `587e0a4b39143d4ed99a2139991e4782762e6b2f`; the head branch auto-deleted. |
| `test/remote-vault-identity-matrix` | `3ef3fc8547c8d3fcdf438339d1d602e628164202` | Superseded parent branch; GH-005 #5175 deleted it after the corrected test was merged in #276. |
| `test/issue-192-jwt-algorithm-rejection` | `062b962ec36baf488dd3743f9904d25cf8179514` | PR #278 merged at `46ae769c1adc4989aa5a2ab1fc2166f219ce3b06`; branch auto-deleted after GH-020 #5184 updated it from main. |
| `test/issue-192-jwt-algorithm-matrix` | `6fcf36f9fa714f680bb1dcc1aa5dea98fec54ba6` | Redundant parent branch; GH-005 #5188 deleted it after the exact file blob was confirmed identical to main. |

All refs in the earlier cleanup table and the subsequent reconciliation are confirmed absent. After this temporary documentation PR #280 merges and its branch is auto-deleted, full branch pagination returns only protected `main`, the Draft auth/device candidate branch for PR #269 and the Draft telemetry candidate branch for PR #273; the active product-candidate PR inventory contains only #269 and #273. Both are intentionally retained as Draft because stable contract promotion remains gated on Android/iOS consumer acceptance under #174/#175. The #272 archive tag is provenance-only and is not a release. Open Issues remain the product's actual acceptance/backlog gates and are classified below.

Brand profile: Android's full profile/archive consumer implementation and synthetic CI are merged (Android PR #268). iOS PR #266 is documentation-only; iOS still lacks equivalent profile/archive ingestion and digest verification. Production profile publication additionally requires owner-approved app/bundle IDs, App Group/Keychain/background identifiers, display name, palette, logo/icon assets and real ZIP archives. Keep #208 open; do not generate placeholders.

Backup/restore: the concrete restore reconciliation CLI, apply target, signed receipt, API/worker startup fence and disposable drill are implemented. The CI drill is evidence of application behavior only, not production RPO/RTO or provider-side erasure. `docs/operations/RESTORE_RECONCILIATION.md` is the authoritative recovery procedure; `BACKUP_RESTORE.md` has been updated to point to it and no longer describes replay as unavailable.


## Highest-priority mobile white-label delivery — 2026-12-12

Ghif #208 is the current highest-priority shared mobile deliverable for Android and iOS. Remaining work includes the iOS profile/archive consumer implementation and publication/validation of the real, owner-approved cross-platform brand profile and immutable platform asset archives. Do not invent application identifiers, palette values, logo/icon assets, API endpoints or event schemas.

- Canonical `ghif.brand-profile/v1` schema and Android/iOS mapping: [PR #210](https://github.com/mojtaba-arvin/ghif/pull/210), merged at `78ffdc895db91387106ba02be1448cfa6b779570`.
- Exact ZIP-byte SHA-256, same-commit profile/archive pinning and safe extraction rules: [PR #218](https://github.com/mojtaba-arvin/ghif/pull/218), merged at `a067ac2e50c2dd31dccee66969b4f8479e561984`.
- Publication-readiness validator and synthetic-only tests: [PR #231](https://github.com/mojtaba-arvin/ghif/pull/231), merged at `fe6ca7fffa0afc648f4dfeb46acea2b5c170a779`. Exact-head run [#48985690123](https://github.com/mojtaba-arvin/ghif/actions/runs/48985690123) passed the schema/profile/archive validator, 49 unit tests, Go/race/integration and backup/restore fixture, Compose E2E, container/multi-architecture builds, branch/commit policy and aggregate policy gate. Post-merge main validation run [#48986100117](https://github.com/mojtaba-arvin/ghif/actions/runs/48986100117) completed successfully on `fe6ca7fffa0afc648f4dfeb46acea2b5c170a779`.
- Android packaging foundation is merged: [PR #262](https://github.com/mojtaba-arvin/android-sim-call-recorder/pull/262) at `46eea9590ebacad27f34d01bbb860a426661b42b`; snapshot refresh [PR #263](https://github.com/mojtaba-arvin/android-sim-call-recorder/pull/263) at `9b2f2b24c74a6b5e1ec240bf7e627a1024f5e674`. The standalone flavor remains independent.
- iOS Ghif scheme/configuration [PR #260](https://github.com/mojtaba-arvin/ios-sim-call-recorder/pull/260) merged at `ac74c519c01db68a57eed1e53652ef5022778310`; [PR #266](https://github.com/mojtaba-arvin/ios-sim-call-recorder/pull/266) only links the canonical profile docs. The inspected iOS `main` still lacks a profile JSON/archive parser and digest verifier; this is a real consumer implementation gap under iOS #247, not an owner-input issue.
- The Ghif validator checks the complete profile when present, exact archive digests, safe ZIP entries, Android adaptive/density launcher resources, and the iOS AppIcon catalog. Android PR #268 consumes the full profile/archive and passed synthetic CI. iOS currently has build configuration and a documentation link only; equivalent profile/archive ingestion remains unimplemented. Until a production profile and real archives are published, schema-only CI explicitly reports “not production-ready”; release callers can require the profile with `--require-profile`.
- Still outstanding for #208: iOS profile JSON/archive ingestion and digest verification; approved Android application ID, iOS bundle ID/App Group/Keychain/background identifiers, display name, palette, logo/icon source assets, and the resulting Android/iOS ZIP archives plus digests. #208 remains open until the iOS consumer implementation and owner inputs are supplied and both consumers validate the same real profile revision.
- Ghif [#174](https://github.com/mojtaba-arvin/ghif/issues/174) and [#175](https://github.com/mojtaba-arvin/ghif/issues/175) remain separate API gates. Auth/device, telemetry and push stay disabled/optional until their own contracts are stable; none may gate offline/local recording. Remote Vault remains a separate optional backup/restore contract.
- Mobile API HTTP coverage advanced in [PR #233](https://github.com/mojtaba-arvin/ghif/pull/233), merged at `35ef28d0f7bbb1c1b4701e0762cab7afa2c0f4e1`: OTP challenge/verify, refresh rotation/replay, device registration/list/revocation and cross-owner denial now have route-level integration tests.
- PR [#237](https://github.com/mojtaba-arvin/ghif/pull/237) merged to protected `main` at `8f3d1a78cc3371ed003c73348717d7743ffd2b92`. It adds OpenAPI/server route conformance, pinned YAML/JSON-Schema validation, deterministic Android/iOS fixtures, unknown-field rejection, OTP resend throttling, idempotent device registration and account-deletion receipt/status HTTP tests. Exact-head run [#48992731536](https://github.com/mojtaba-arvin/ghif/actions/runs/48992731536) passed Go race/integration, backup/restore drill, Compose E2E, container images, documentation and policy checks; live Kotlin/Swift adapter run [#48992731548](https://github.com/mojtaba-arvin/ghif/actions/runs/48992731548) passed. Keep the spec at `1.0.0-draft.1` until Android/iOS consumer acceptance and stable-contract promotion; do not imply stable-v1 conformance.

## Historical upload durability implementation checkpoint — 2026-12-12 (after PR #228)

- PR [#204](https://github.com/mojtaba-arvin/ghif/pull/204) merged at `6e5fa7439d596140cbc614c8e90e48b16b0327c6` and covers hard process termination/restart at the part-object write and durable part-receipt boundaries (DUR-004..005).
- PR [#206](https://github.com/mojtaba-arvin/ghif/pull/206) merged to protected `main` at `99824db26944ee1682f00b3794bea01b15ad8768`; exact PR head was `943f90dc04ea109adbf47a991cb6d9a29dcc470d`. Its subprocess tests cover interrupted finalization claim, final-object write before metadata publication, committed finalization before response, cleanup claim, object deletion, and cleanup ledger completion (DUR-006..010).
- PR [#225](https://github.com/mojtaba-arvin/ghif/pull/225) merged to protected `main` at `2f4b48ff7e4421c9791d388a77f8e7563a86a35e`; exact PR head was `271a217c358e03ea3331ef5b543aa4281ac62ba1`. It adds the remaining implementation slices DUR-011..015: database acknowledgement-failure recovery; same-key idempotency replay and changed-payload conflict across a hard process restart; durable per-user staged-byte reservations with a concurrent multi-device quota race; and bounded streaming with a five-minute total request-body deadline, typed 408 timeout and durable partial-object cleanup.
- PR [#228](https://github.com/mojtaba-arvin/ghif/pull/228) merged to protected `main` at `e6dbcdfc7ccf9c6e6503ce6be6dd778eec1dc988`; exact PR head was `5bfaba12b3cb4c1d0d3bb0c7b474b6dbc5845c6a`. It closes the remaining local implementation slices DUR-001..003 with PostgreSQL + MinIO Compose E2E: durable part receipt survives a lost response and identical retry; two concurrent identical PUTs return the same receipt; and two different payloads for one part number produce one winner plus `409 PART_CONFLICT` without overwriting the stored object. The concurrent identical path now waits for the in-flight durable receipt when size/hash match.
- Exact-head Go/race/integration, Compose E2E, container-image/Compose-profile, Kotlin/Swift adapter, branch-name, commit-message, changed-path and Policy Gate checks passed in [run #48981154550](https://github.com/mojtaba-arvin/ghif/actions/runs/48981154550); adapter conformance also passed in [run #48981154504](https://github.com/mojtaba-arvin/ghif/actions/runs/48981154504). Both runs were tied to exact PR head `5bfaba12b3cb4c1d0d3bb0c7b474b6dbc5845c6a`.
- PR #225 also expands Compose E2E to execute every `TestCompose*` durability case against disposable PostgreSQL + MinIO, including crash/restart, acknowledgement fault, quota race and slow-body cleanup.
- Exact-head Go, Compose E2E, container-image, documentation, branch-name, commit-message, changed-path and aggregate Policy Gate checks passed in [run #48974495518](https://github.com/mojtaba-arvin/ghif/actions/runs/48974495518). Kotlin and Swift live adapters passed against disposable Ghif in [run #48974495522](https://github.com/mojtaba-arvin/ghif/actions/runs/48974495522). Both runs were tied to exact PR head `271a217c358e03ea3331ef5b543aa4281ac62ba1`.
- The unique branch `test/issue-194-finalization-cleanup-crash` was merged through PR #206 and is no longer present in the remote branch inventory. Its three commits remain reachable through the merged PR history.
- Issue [#194](https://github.com/mojtaba-arvin/ghif/issues/194) remains open. Exact source head `f544d8cbfd92ee295f3ce26980fed594e8b5a8f5` (merged as `8f3d1a78cc3371ed003c73348717d7743ffd2b92`) passed `go test -p 1 -race ./...`; `internal/recordings` passed in 9.064s with all 15 local DUR cases present and the disposable PostgreSQL/MinIO environment enabled. Provenance: Remote Vault Contract main `453aef8ca889c58771c7cd2b2877856041e0756c`, OpenAPI `1.0.0-draft.7`, MinIO `ghcr.io/coollabsio/minio@sha256:69b55a1c1c5dc285ce04db96689f5b2102317fc77a50680a1874ca6efd1c87f9`; PR #241 merged and exact-head run [#48998773553](https://github.com/mojtaba-arvin/ghif/actions/runs/48998773553) passed with PostgreSQL 17.2 Bookworm pinned to `sha256:3267c505060a0052e5aa6e5175a7b41ab6b04da2f8c4540fc6e98a37210aa2d3` across the PR service, Compose stack and backup/restore drill. Both Go and Compose jobs verified the exact RepoDigest; the paired backup/restore and tombstone pre-replay fixture passed. The immutable service-image provenance gate is complete; independent Contract #19 and production operational acceptance remain open. Contract #19 remains open until independent acceptance. Disposable CI does not establish production RPO/RTO, provider erasure, backup expiry or stable Remote Vault v1 conformance.

## Historical receipt-security checkpoint — 2026-12-12

- PR [#196](https://github.com/mojtaba-arvin/ghif/pull/196) merged to protected `main` at `2f311e87781d1a49d571906313153014c986be68`. New deletion receipts use a dedicated, domain-separated HMAC-SHA-256 key; records carry digest version and key ID, raw receipts are not stored, and legacy SHA-256 rows remain readable.
- Exact PR head `575b33f65fc24537f8ec57267e7cd14ff784d93e` passed Go unit/race/integration, static analysis, backup/restore fixtures, Compose, container-image and policy checks in [run #48945889721](https://github.com/mojtaba-arvin/ghif/actions/runs/48945889721).
- The same exact head passed [live Kotlin/Swift conformance run #48945889737](https://github.com/mojtaba-arvin/ghif/actions/runs/48945889737): 49/49 applicable cases for each adapter against disposable Ghif, PostgreSQL and MinIO. PostgreSQL and Swift test images were pinned by digest.
- PR [#198](https://github.com/mojtaba-arvin/ghif/pull/198) merged as `b1f2e810bc4013b67fdf23952fb1bf05eea6335c`. Exact head `d925f19752a686b329d757ac7529c76b1f196166` passed Go unit/race/integration, backup/restore, static analysis, Compose, multi-architecture images and policy run [#48947647002](https://github.com/mojtaba-arvin/ghif/actions/runs/48947647002); live Kotlin/Swift conformance run [#48947647005](https://github.com/mojtaba-arvin/ghif/actions/runs/48947647005) passed 49/49 cases for each adapter.
- PR [#222](https://github.com/mojtaba-arvin/ghif/pull/222) merged to protected `main` at `c48d210d52915ef06d1775daa6ca4a5f67a00949`; exact PR head `1437c9c6e1f4dd80ccdd39bdff13ede2ad3a118f`. It implements a bounded owner-configured receipt HMAC keyring (one active plus up to three retained verification keys), verifies existing rows by persisted key ID, issues new receipts only with the active key, preserves legacy single-key migration input and fails closed on ambiguous dual configuration. It also adds signed negative access-token claim cases. Exact-head Go, Compose, container, docs, branch/commit and Policy Gate checks passed in [run #48971855146](https://github.com/mojtaba-arvin/ghif/actions/runs/48971855146); Kotlin/Swift live adapters passed in [run #48971855150](https://github.com/mojtaba-arvin/ghif/actions/runs/48971855150).
- Receipt status polling now has initial per-IP (60/minute) and per-canonical-receipt (30/minute) limits; malformed, non-canonical and unknown receipt attempts are limited to 10/IP/minute and return `429 RATE_LIMITED` with `Retry-After: 60` after the threshold. Only HMAC-derived bucket identifiers and counters are persisted; raw IPs and receipts are not stored. Counters saturate at threshold+1 and stale rows are pruned after 24 hours.
- PR [#252](https://github.com/mojtaba-arvin/ghif/pull/252) advances the remaining abuse-control slice with per-network/global status and invalid-receipt limits, escalating adaptive throttling, distributed-guessing detection, pseudonymous security events, and bounded event/counter retention. Merge only after exact-head Go, Compose, container and live Kotlin/Swift checks pass.
- Issue #193 remains open for the full CRY-001..016 live vectors, canonical/wrong/cross-context receipt behavior, digest-at-rest and log-redaction evidence, operational key ownership/overlap/retirement and emergency-compromise drills, and production alerting/runbooks. These local controls do not establish independent contract acceptance or stable-v1 conformance.

- Receipt-key rotation uses one active key and up to three retained verification keys. Removing a retained key invalidates receipts signed by it; the implementation does not re-key existing HMAC digests. Operators must retain each key for as long as rows using its key ID remain valid.
- This evidence does not establish provider-side erasure, backup expiry, production RPO/RTO, or stable-v1 conformance. Contract security gates 18–21 and umbrella issue #12 remain release blockers.

## Historical identity-token checkpoint — 2026-12-12

- PR [#201](https://github.com/mojtaba-arvin/ghif/pull/201) merged to protected `main` as `5589525739fee3ecdd9170e5b7addfcf585ee27e`; exact PR head `598ab37fcca4e957c12f2b9485aa3ae44a20b138`.
- PR [#222](https://github.com/mojtaba-arvin/ghif/pull/222) adds signed negative-token claim cases for wrong issuer, expiry, future `nbf`, `exp <= iat`, excessive lifetime and future issue time. Its exact-head Go/Compose/container/policy checks and live Kotlin/Swift adapter checks passed; this is additional local parser coverage, not the complete IDN-001..014 live contract matrix.
- The implementation adds strict `at+jwt` Ed25519 access tokens, canonical `vault:read` / `vault:write` scopes, strict claim/header validation, an operator-provisioned public verification-key set with bounded active/previous overlap, public-only JWKS publication, Remote Vault scope enforcement and receipt-authorized deletion replay after session revocation.
- Exact-head [live Kotlin/Swift run #48954378183](https://github.com/mojtaba-arvin/ghif/actions/runs/48954378183) passed 49/49 cases for each adapter. [Policy run #48954378136](https://github.com/mojtaba-arvin/ghif/actions/runs/48954378136) passed Go unit/race/integration, backup/restore fixture, static analysis, Compose, multi-architecture container images, documentation, branch/commit policy and the required aggregate gate.
- The accepted implementation currently uses an out-of-band local key-set trust profile. Ghif does not fetch or refresh remote JWKS, implement unknown-`kid` remote refresh, or define remote-JWKS outage caching behavior. The profile requires independent acceptance against Remote Vault security gate 18.
- Issue #192 remains open until IDN-001..014 run as explicit live identity vectors, the local-key-set profile is independently accepted (or trusted remote-JWKS support is implemented), and operator rollout/cache/retirement/emergency-invalidation evidence is recorded. PR #276 merged `TestRemoteVaultIdentityAuthorizationMatrix` for bearer claim rejection, scope enforcement, session revocation and subject/device isolation; PR #278 adds missing-kid, HS256, alg=none and duplicate Authorization-header rejection. Live Kotlin/Swift adapter runs #49140356365 and #49142399039 passed against four disposable identities. This does not close the independent trust-profile or production gates. Do not claim stable Remote Vault v1 conformance.
- Issue #193 remains open for the remaining receipt abuse-control requirements. For #194, [PR #204](https://github.com/mojtaba-arvin/ghif/pull/204) adds hard process-crash/restart coverage for DUR-004 and DUR-005, including orphan-object cleanup and durable receipt replay. The shared DUR-001..015 live matrix is still open; live Kotlin/Swift adapter runs #49140356365 and #49142399039 cover adapter AUTH/SESS/DEV/IDEM/PAGE/DEL/UP/COMP/DL/SIZE/ACCDEL vectors and are not durability-vector evidence. Service recreation alone is not hard process-termination evidence.

**Previous baseline (2026-12-11):** This roadmap refresh is based on protected `main` commit `37ea60a5e292788b465624f344883dfe7e71b0dd`. The self-hosted modular-monolith core remains merged: identity/device lifecycle, resumable recording ingestion, validated and authorized media, durable processing/outbox, optional managed worker and VoxPipe OIDC adapter, tenant-safe transcript result persistence/API, local deletion and retention holds, non-root multi-architecture images, and paired disposable PostgreSQL/object-store fixtures. PR #176 records the accepted mobile-client and telemetry ownership architecture; PR #182 publishes the initial mobile session-inspection route and OpenAPI contract; PR #179 aligns Remote Vault media/deletion projections and adds live Kotlin/Swift conformance against disposable Ghif, PostgreSQL and MinIO; PR #178's changed-path CI routing is on `main`. PR #184 merged the concrete PostgreSQL/MinIO restore target and CLI (`f73f8688706656ede5a94e6789f84f18698b9208`); PR #188 merged the full pre-deletion replay drill and updated operator runbook (`37ea60a5e292788b465624f344883dfe7e71b0dd`). The six-event/nine-action drill, partial-failure retry, repeated replay, tenant isolation, active/released/expired holds, signed receipt, Go/race, Compose, multi-architecture images and policy checks passed in workflow #48817501877. #116 and #117 are closed; #118's final runbook status is being reconciled in this documentation PR. PR #187 adds Gateway-correlated live workflow dispatch; its exact-main dispatch request is queued. Superseded branch refs have been reviewed and are being removed through Gateway with expected-SHA checks; the mobile session branch has already been deleted and no unique unmerged implementation remains in the stale refs. The post-merge image publication run #48776554162 still fails in worker provenance attestation with an upstream transparency-log HTTP 500; image build/push steps pass, but digest-summary is skipped, so publication is not fully verified. #68 (provider-side erasure/backup evidence) and #91 (real credentialed dispatch in an operator-controlled deployment) remain external acceptance gates. Remote Vault remains optional and independently versioned; no provider erasure, paid execution, stable-v1 conformance or production RPO/RTO is claimed.

## Execution waves (2026-12-04)

- **Wave A — independent external acceptance:** #68 (VoxPipe provider-retention/receipt contract) and #91 (operator-controlled real dispatch smoke) can progress independently. Both require evidence from separately operated systems; Ghif code must fail closed and retain truthful pending/exception states until that evidence exists.
- **Wave B1 — operator hold lifecycle:** #111 and #121 are merged. PR #122 added the validated reference hash, finite operator role and stable register reference in schema-v2 events while retaining v1 verification; it merged at `ce2fe54c9346c1552e181279d2ff2360aae64e6a` after exact-head checks and post-merge container-image workflow #47558858308 passed.
- **Wave B2 — restore-time privacy recovery:** #115 read-only plan, PR #130 receipt ledger/verification CLI, #116 concrete PostgreSQL/MinIO apply target and #117 full pre-deletion restore drill are merged. PR #188 also reconciles the operator runbook with the shipped snapshot/apply/verify-restore interface; this roadmap/runbook status refresh is #118's final documentation follow-up. Keep restored ingress and workers fenced for every real recovery until the current independent register is replayed and its signed receipt covers the current head; CI drill success is not production RPO/RTO evidence.
- **Wave C — project umbrella and contract handoff:** #1 tracks the above gates; #2's standalone contract draft is already published externally and remaining conformance/security tasks are owned by that repository. Do not block Ghif local self-hosting on Remote Vault stable-v1 approval.
- **Wave D — first-party mobile and product telemetry:** PR #176 records the accepted ownership boundary and PR #182 adds initial session inspection/OpenAPI contract coverage. #174 (stable mobile auth/device API) and #175 (privacy-safe telemetry/KPI projections) are complete and closed; production telemetry activation remains operator-managed. Neither depends on Remote Vault stable-v1.



## Product goal

Ghif is a self-hostable Go modular-monolith backend/control plane. It owns identity, devices, recording metadata and lifecycle, validated media storage and delivery, and optional processing orchestration.

Android and iOS remain independent clients. Ghif does not require mobile implementation details or Remote Vault adoption. VoxPipe remains an independent speech-processing engine called only through its versioned public Consumer API. Ghif owns account, device, recording and orchestration behavior.

## G0 — Repository and architecture foundation

- [x] Go HTTP foundation, structured logging, health/readiness endpoints and graceful shutdown (#14).
- [x] PostgreSQL, ordered SQL migrations, local Compose and MinIO/S3-compatible storage (#15).
- [x] Identity, OTP challenge/verification, refresh-token rotation and device registry (#17).
- [x] Local-only environment examples, no paid cloud dependency and no real SMS in CI.
- [x] Verify strict required-check enforcement in the live main ruleset with an empty bypass list (#11; ruleset 28536595).
- Keep MIT license unchanged (#3); Remote Vault #2 remains provisional.

**Exit:** a clean checkout starts PostgreSQL/MinIO locally and runs deterministic tests without paid services or production secrets.

## G1 — Identity and devices (merged)

- [x] E.164 phone identity and OTP challenge/verify lifecycle.
- [x] Provider-neutral OTP delivery, test-only fake and opt-in owner-configured Kavenegar adapter.
- [x] Keyed OTP verifiers, expiry, attempt limits, resend cooldown and rate limits.
- [x] EdDSA access-token validation, opaque refresh-token rotation/reuse detection and session/device registry.
- [x] Device registration, ownership and revocation.
- [x] Strict `at+jwt` Ed25519 access tokens with `vault:read` / `vault:write` scopes, public-only JWKS and bounded active/previous local verification-key overlap (PR #201; merge SHA `5589525739fee3ecdd9170e5b7addfcf585ee27e`).
- [x] Add signed negative-token claim tests for issuer/time/lifetime rejection and receipt HMAC keyring overlap/retirement coverage (PR #222; merge SHA `c48d210d52915ef06d1775daa6ca4a5f67a00949`).
- [x] Execute IDN-001..014 Go integration vectors and Kotlin/Swift adapter conformance against the pinned draft contract. PR #533 implements trusted issuer-scoped JWKS verification (bounded fetch/cache/refresh, strict Ed25519 validation, unknown-`kid` refresh, fail-closed outage handling and cache invalidation); its exact-head checks passed in runs #51936395784, #51936395739 and #51936395730. Production issuer/key custody, replica rollout, measured cache freshness/revocation, tenant-membership configuration and emergency invalidation remain under #534; disposable CI is not production or stable-v1 acceptance.
- [x] Merge Ghif PR #78: receipt-based account deletion, immediate session/device revocation, local cleanup scheduling and truthful provider-pending state.
- [x] Merge Ghif PR #84 privacy follow-up: in-flight provider-reference fencing, operator-managed legal holds, explicit retention-exception state, held-result preservation and restart/retry/cross-tenant tests. Provider-side erasure remains tracked by #68 / VoxPipe #312. Restore-time tombstone replay was completed through #116/#117/#118 and PRs #184/#188/#189; parent #88 closed on 2026-12-11. Production RPO/RTO, off-host backup expiry and provider-side erasure remain separate operational/provider evidence gates (#68/#194).

## G2 — Recording ingestion, validation and media delivery

- [x] Streaming upload sessions, resumable chunks, bounded sizes/timeouts and PostgreSQL lifecycle/cleanup ledger (#18; merge commit 1ff689b26872bec1aec35057511c87aa46a993c8).
- [x] Finalization means durable object storage, integrity verification and committed metadata; it never means processing succeeded.
- [x] Independent media parsing and verified metadata/state (#35; PR #37 merge commit 5fc599a369134382e6285ec3289c230036f96de4).
- [x] Initial supported media scope is RIFF/WAVE PCM only. Client MIME/duration remain untrusted declarations; verified duration is parsed independently.
- [x] Authenticated user/device-scoped media streaming and download (#34; PR #39 merge commit aa0acc7f46fb70956b81958a2b210c94a7fa4808).
- [x] Missing/corrupt/deleted assets fail closed. Delivery pre-verifies object size/SHA, streams with bounded memory and holds a shared DB lock until response completion/cancellation.
- [ ] Additional containers/codecs, range requests, transcoding and derived media variants.

**Exit:** recordings can be uploaded, independently validated, retrieved under authorization and deleted without requiring processing or VoxPipe.

## G3 — Durable processing and VoxPipe adapter

- [x] Durable processing job and transactional outbox schema (migration 000023) in PR #44.
- [x] Lease-fenced claims, stale-lease recovery, provider-session persistence, status polling and bounded retry/backoff scaffold.
- [x] Provider-neutral interface and HTTP adapter using only VoxPipe's versioned public Consumer API; sends actual audio bytes, never storage keys or URLs.
- [x] Storage-backed VerifiedMediaSource resolves only by recording/user/device IDs and verifies object size, SHA-256 and accepted WAV validation (PR #62).
- [x] Recording finalization inserts the processing job and outbox atomically with the uploaded-state transition; replay remains idempotent (PR #62).
- [x] Add an explicitly managed worker process with bounded concurrency, graceful shutdown, health/readiness and opt-in processing Compose profile (PR #73). Processing remains disabled by default.
- [x] Add authenticated owner/device-scoped local processing status API (PR #70).
- [x] Merge VoxPipe PR #305: tenant-scoped versioned result endpoint, immutable revision pinning, bounded pagination and dedicated `transcript:result:read` scope; exact-head API/PostgreSQL, storage and backup/restore checks passed.
- [x] Merge Ghif PR #84: result paging/revision pinning, immutable normalized result persistence, canonical hash verification, authenticated owner/device result API and success only after durable persistence (#45 / #67).
- [x] Merge Ghif PR #84 Compose acceptance: API/worker readiness health checks, default-profile isolation, processing-profile fail-closed behavior, restart/lease recovery, retries, cancellation and cross-user denial.
- [ ] Configure real VoxPipe credentials/tenant mapping only in an operator environment; never commit or fabricate credentials.

**Exit:** the deterministic self-hosted Compose path now exercises upload-to-result, worker recovery/retry and authorized result retrieval with a fake provider. Real credentialed provider dispatch/revocation remains an operator-controlled acceptance gate in #91; do not conflate the two.

## G4 — Product APIs and operational completeness

- [x] Complete and verify the versioned Android/iOS identity and device API contract (#174): the stable server contract and Android/iOS consumer pins are merged; exact-version route/schema and consumer conformance passed, and #174 was closed as completed. Production SMS remains operator-managed and is not a CI requirement.
- [x] Complete privacy-safe mobile telemetry and KPI delivery (#175): stable telemetry v1.0.0 is published in PR #337; Android PR #312 and iOS PR #291 pin the immutable contract/schema/fixture blobs and pass exact-version consumer conformance. Disposable local Compose deployment qualification passed in Ghif PR #359 run #49718962424 with ephemeral test-only credentials, authenticated synthetic ingest, duplicate idempotency and protected aggregate KPI checks. #175 closed as completed on 2026-12-16. Production activation remains operator-managed and disabled by default; store installs and APNs/FCM delivery receipts remain separate sources.
- [x] Record the mobile/client ownership and privacy boundary in `docs/architecture/mobile-client-integration.md` (PR #176) and publish initial session inspection/OpenAPI coverage (PR #182); remaining implementation is tracked in #174/#175.
- User-owned device and recording list/detail APIs.
- Upload and processing status, transcript/insights availability.
- Search, pagination and filters with tenant authorization.
- Retention, deletion, export and account controls.
- Auditable user-visible errors and operational diagnostics.

## G5 — Security, reliability and release

- Threat model, authorization/tenant isolation, abuse and rate-limit tests.
- [x] Execute CRY-001..016 implementation vectors on exact current `main`: 16 PASS, 0 FAIL, 0 SKIP (run #51306756664); the explicit per-vector report is merged in PR #462. [ ] Remaining gate 20 acceptance under #193: operator key custody/compromise/retirement and alert drills, deployed edge-proxy/load-balancer redaction, production alert delivery and independent contract/security review. No stable-v1 approval is implied.
- [x] Add durable part-receipt lost-response/retry and concurrent same/different-payload vectors DUR-001..003 against PostgreSQL + MinIO (PR #228; exact-head runs #48981154550 and #48981154504).
- [x] Add hard process-crash/restart tests for DUR-004..010, including orphan cleanup, durable receipt replay, finalization and cleanup recovery (PRs #204/#206; #194; gate 19).
- [x] Implement and validate DUR-011..015 slices for acknowledgement failure, idempotency replay/conflict, per-user quota races and bounded streaming/timeout cleanup against disposable PostgreSQL + MinIO (PR #225; exact-head runs #48974495518 and #48974495522).
- [x] Execute the local DUR-001..015 integration suite on current main tree `46ae769c1adc4989aa5a2ab1fc2166f219ce3b06` with `go test -p 1 -race ./...`; the exact tested PR head `062b962ec36baf488dd3743f9904d25cf8179514` has the same tree and passed in run #49142399048, including Compose E2E and backup/restore evidence.
- [x] Pin PostgreSQL 17.2 Bookworm by immutable digest and rerun the Go/race, Compose and paired backup/restore durability checks; exact RepoDigest verified in run #48998773553. [ ] Independent Remote Vault Contract #19 acceptance, production RPO/RTO, operator-controlled off-host backup expiry, and authoritative provider/backup deletion receipts remain open under #194/#68; no production recovery claim is implied.
- [ ] Complete independent first-party key-set trust-profile acceptance, remote-JWKS gap/decision, measured rollout/revocation bounds and production issuer/key custody (#192; gate 18). The exact-main IDN-001..014 implementation vectors have passed; implementation success does not equal independent trust-profile acceptance.
- [x] Implement and pass the disposable PostgreSQL/MinIO backup-restore + signed tombstone replay drill (PRs #184/#188; run #48817501877). Production RPO/RTO, off-host backup expiry and provider-side deletion remain unverified and are not claimed.
- Object-store lifecycle and deletion verification.
- Observability, alerting, cost controls and incident/runbook.
- [ ] Versioned self-hosted release with migration upgrade/rollback guide. Current GHCR-only unreleased distribution and the no-GitHub-Release decision are documented in `docs/operations/RELEASE_POLICY.md`; do not create a version/tag until the release decision gate is met.
- Multi-tenant operational hardening only when a concrete deployment requires it.

## Explicit non-goals for MVP

- Microservices, Kubernetes and distributed deployment complexity.
- Paid AI execution or paid SMS as a required CI dependency.
- Speech-to-Action, agent automation and workflow execution.
- Full enterprise billing and organization management.
- Mandatory cloud provider lock-in or mobile-client coupling.
- Stable Remote Vault v1 before explicit owner approval.

## Issue map

- #1 — project foundation and modular-monolith delivery.
- #2 — standalone Remote Vault contract; a public MIT draft (`1.0.0-draft.1`) is published in [remote-vault-contract](https://github.com/mojtaba-arvin/remote-vault-contract). Mock-server, language adapters, conformance and security gates remain in that repository; no stable v1 claim.
- #3 — MIT license; unchanged.
- #11 — required CI policy gate on protected main; live ruleset configured, enforcement evidence still tracked.
- #14 — HTTP foundation; merged.
- #15 — PostgreSQL, migrations, Compose and MinIO/S3 infrastructure; merged.
- #17 — identity, OTP, sessions and device registry; merged.
- #18 — recording ingestion; merged.
- #19 — durable processing and VoxPipe adapter; scaffold PR #44 merged, end-to-end completion tracked by #45.
- #45 — verified media enqueue (#62), managed worker runtime (#73), result integration and Compose acceptance (#84) are merged. Real provider dispatch is separately gated by #91.
- #46 — local revocation/cleanup (#78), operator legal holds and in-flight deletion fencing (#84) are merged. Provider erasure remains #68; local restore-time replay was completed and #88 closed after #116/#117/#118 and PRs #184/#188/#189.
- #47 — operator backup/restore runbook; merged (PRs #56/#61).
- #49 — disposable paired restore drill; merged; CI-only evidence, no production RPO/RTO claim.
- #67 — VoxPipe Consumer API (#305) and Ghif result persistence/client integration (#84) are merged.
- #68 — provider-side erasure receipts and backup-retention guarantees remain open across Ghif and VoxPipe #312. VoxPipe #304 local erasure is merged, but local completion, Deepgram MIP opt-out, and test evidence are not provider deletion receipts. Backup expiry and legal-hold evidence remain separately unresolved (#327/#328).
- #71 — non-root API/worker images, default self-hosted Compose stack, multi-architecture GHCR/SBOM/provenance and API/worker Compose readiness/fail-closed profile verification (#84) are merged. Real deployment acceptance is separate in #91.
- #34 — authorized media delivery; merged.
- #35 — independent media validation and verified metadata; merged.
- #88 — restore-time deletion tombstone replay; signed register, read-only plan, apply coordinator/receipt verification and API/worker startup fence are merged. Concrete PostgreSQL/MinIO target (#116), full pre-deletion restore drill (#117) and the shipped operator runbook (#118) are complete; #116/#117/#118 and parent #88 were all closed on 2026-12-11. Disposable CI proves implementation behavior only; production RPO/RTO, off-host backup expiry and provider-side erasure remain separate gates (#68/#194).
- #192 — first-party access-token hardening implementation is complete and closed: PRs #201, #276, #278 and trusted-JWKS implementation PR #533 are merged; IDN-001..014, exact-head policy and Kotlin/Swift adapter checks passed. Production trusted-JWKS rollout, issuer/key custody, measured revocation bounds and tenant-membership acceptance are tracked separately in #534.
- #193 — receipt abuse-control and alert-delivery implementation: keyed receipt digests/keyring, per-IP/per-receipt and per-network/global adaptive throttling, bounded security telemetry/retention, CRY-001..016 conformance and the durable signed-webhook alert outbox/worker are merged and exact-head CI-verified (including PR #516). Remaining acceptance is operational: production key custody/overlap/compromise drills, a real alert destination and receiver receipt/incident drill, deployed edge-proxy redaction, and independent Remote Vault contract review.
- #194 — the complete DUR-001..015 disposable integration matrix passed 15/15 (0 FAIL, 0 SKIP) on exact GHif source `d15d4a4dc21cde2db852b2766e47a1d35f718764` in run #51871365033, using pinned PostgreSQL/MinIO images and Remote Vault Contract profile SHA `16349836ffecf0a3c4af962d319d527879f52821`. GHif-owned execution/evidence work is complete; independent Contract #19 acceptance, production RPO/RTO, off-host backup expiry and provider-side erasure remain open.
- #99/#109 — the opt-in Remote Vault adapter and GHif-owned deletion/status semantics are implemented; #109 is closed. Draft.7 disposable conformance includes IDN-001..014, DUR-001..015, CRY-001..016 and live Kotlin/Swift adapters. Keep #99 open only for independent Remote Vault contract/security acceptance and production/provider gates (#534, #193, #194, #68), plus downstream native-client acceptance (#306/#310); no stable-v1 or provider-erasure claim follows from CI.
- #174 — versioned mobile auth/device API contract; PR #237 merged route/schema conformance and deterministic fixtures. Draft PR #269 is the stable-v1 promotion candidate; keep open until Android/iOS consumer acceptance passes. The published `1.0.0-draft.1` contract is not stable-v1.
- #175 — PRs #240/#249/#253/#261/#264 merged the event contract, bounded authenticated ingestion, idempotency, rate limits, HTTP coverage, account-linked KPI projection/retention, operator-only KPI query and failure-injected analytics-outage isolation proof. Draft PR #273 is the stable-v1 telemetry candidate; Android/iOS bounded offline queue adapters, stable-contract promotion and consumer acceptance remain open. Store-reported installs and APNs/FCM delivery receipts remain distinct external sources.


### Native iOS exact-head rerun — 2026-12-26 (latest downstream acceptance)

- iOS-owned PR [#363](https://github.com/mojtaba-arvin/ios-sim-call-recorder/pull/363) currently targets exact head `1fa273d302b3923452fb92b185d45fc7be6c3b91`.
- Gateway GH-001 qualification for `mojtaba-arvin/ios-sim-call-recorder` was admitted (`dispatch_authorized=true`; Gateway request [#17403](https://github.com/mojtaba-arvin/github-agent-gateway/issues/17403)).
- Exact-head Release Preflight [#51964121037](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/51964121037): change classification passed; all remaining matrix jobs were queued at the latest read-back.
- Exact-head Product E2E [#51964255822](https://github.com/mojtaba-arvin/ios-sim-call-recorder/actions/runs/51964255822): pinned VoxPipe image build/manifest packaging was still running at the latest read-back. Native OTP/XCTest/upload/transcript/restart assertions, sanitized acceptance artifact and cleanup have not yet been verified on this run.
- PR #363 moves Simulator build/boot before Docker startup, disables automatic Swift package resolution/updates during Xcode destination discovery, persists and reuses the same validated Simulator UUID, and fails closed if CoreSimulator no longer exposes it. Its regression test asserts build-before-Docker-before-backend-before-product-E2E ordering.
- Keep GHif #306/#310 open until the exact-head native flow passes OTP, WAV upload, transcript projection, app-restart restoration, sanitized evidence upload and cleanup. Independent human security review #313 is separate and cannot be replaced by CI. Do not change GHif OTP/backend code without new backend-specific failure evidence.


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
