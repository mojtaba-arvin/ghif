# Live Remote Vault conformance against Ghif

The `remote-vault-live-conformance` workflow runs the pinned Kotlin and Swift Contract adapters against a disposable Ghif API, PostgreSQL and MinIO instance.

## Current source and contract pins — 2026-12-23

- **Current protected Ghif main baseline:** `cd380c340cd85ce304c6a6a30a7783e35f10ed6f`, the pre-merge base for documentation PR #495. The runtime implementation baseline remains the PR #489 tree merged at `c60ea70b342587c7c72af35298e26ef895652a1f`. Comparing c60 to cd380 shows only documentation paths (README, Roadmap and this live-conformance note); PR #495 adds documentation-only updates. Do not treat any documentation SHA as a new runtime build.
- **Live workflow contract checkout:** `.github/workflows/remote-vault-live-conformance.yml` pins `mojtaba-arvin/remote-vault-contract@f5b780e1542ae781812fc6e2b9c456aecd7fc825`, whose contract version is `1.0.0-draft.7`. This is the reviewed immutable consumer pin; do not advance it merely because the contract repository's default branch moves.
- **Latest passing Kotlin/Swift live adapter run:** [run #51384238668](https://github.com/mojtaba-arvin/ghif/actions/runs/51384238668) completed successfully on the exact final PR #489 head `7b93e167140df4ea280bf70cbd59c989a01408fd`. Both Kotlin and Swift adapters passed against disposable Ghif/PostgreSQL/MinIO services. PR #489 merged the tested runtime tree to protected main at `c60ea70b342587c7c72af35298e26ef895652a1f`; this is exact-PR-head evidence for the merged runtime baseline, not a separately dispatched conformance run on documentation-only main `cd380c3`.
- **Current-main evidence boundary:** completed main pending-work refreshes include [run #51419149850](https://github.com/mojtaba-arvin/ghif/actions/runs/51419149850) and the later [run #51419439251](https://github.com/mojtaba-arvin/ghif/actions/runs/51419439251), both successful. No new Kotlin/Swift live-conformance run is claimed for `cd380c3`; its changes after the tested runtime merge are documentation-only.
- The 50 applicable draft.7 adapter cases remain AUTH-001..003, SESS-001..002, DEV-001..010, IDEM-001..002, PAGE-001..002, DEL-001..002, UP-001..011, COMP-001..002, DL-001..010, SIZE-001 and ACCDEL-001..005. This workflow does not execute the full IDN-001..014, DUR-001..015 or CRY-001..016 security profiles.
- These results do not establish stable-v1 approval, provider-side erasure, off-host backup expiry, Object Lock, production RPO/RTO, production alert delivery or operator evidence. Those remain separate acceptance gates.
## Safety model

- Every run creates a fresh PostgreSQL service and MinIO container.
- Four isolated test users, devices and sessions are created by the fixture helper. Two subjects are reserved for Kotlin and two for Swift because each adapter performs destructive deletion checks.
- Access-token signing keys, peppers, tombstone keys, cursor keys and MinIO credentials are generated per run. No repository secrets or production credentials are used.
- Both adapters run with live-server, mutating-conformance and disposable-identity flags enabled.
- The API base URL includes Ghif's `/remote-vault` mount prefix.
- PostgreSQL and MinIO are destroyed with the GitHub-hosted runner. The workflow never connects to an external provider or production bucket.

## Coverage and non-claims

The workflow validates the real Ghif HTTP boundary, authentication, tenant isolation, upload/finalize, media Range/If-Range/Content-Digest, recording deletion and account-deletion projections. The currently exercised 50 cases per adapter are AUTH-001..003, SESS-001..002, DEV-001..010, IDEM-001..002, PAGE-001..002, DEL-001..002, UP-001..011, COMP-001..002, DL-001..010, SIZE-001 and ACCDEL-001..005.

This workflow does **not** execute the full IDN-001..014, DUR-001..015 or CRY-001..016 security profiles. It does not claim Deepgram/provider erasure, off-host backup expiry, Object Lock, production RPO/RTO, production alert delivery or operator evidence. Those remain separate acceptance gates. Disposable adapter success is not Production Acceptance.


Immutable inputs for run #49063167533: PostgreSQL `postgres@sha256:3267c505060a0052e5aa6e5175a7b41ab6b04da2f8c4540fc6e98a37210aa2d3`; MinIO `ghcr.io/coollabsio/minio@sha256:69b55a1c1c5dc285ce04db96689f5b2102317fc77a50680a1874ca6efd1c87f9`; Swift `swift:6.0.3-jammy@sha256:ae8eacc602559b7060d5aabdfcdf69f79a9fcaac778162ec1be291b71c018331`; Kotlin compiler archive SHA-256 `eed3e0c994d7588d27f74e80c5623a97118006d78ed2c5bb756af97903815a27`.
