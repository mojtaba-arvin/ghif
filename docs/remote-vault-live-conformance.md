# Live Remote Vault conformance against Ghif

The `remote-vault-live-conformance` workflow runs the pinned Kotlin and Swift Contract adapters against a disposable Ghif API, PostgreSQL and MinIO instance.

## Current source and contract pins — 2026-12-26

- **Protected Ghif main:** documentation commit `d15d4a4dc21cde2db852b2766e47a1d35f718764`; the runtime baseline after PR #516 is `224795149d0060589a349f6dd71ac70b2dca842d`. PR #518 only reconciles README/roadmap documentation.
- **Live workflow contract checkout:** `.github/workflows/remote-vault-live-conformance.yml` now pins `mojtaba-arvin/remote-vault-contract@bc292a9d0633d8869b6d96b454bb371d8b5c0e2c`, contract version `1.0.0-draft.7`. This is the exact merged main commit for upstream PR #180, which adds shared ERR-001 and Kotlin/Swift assertions.
- **Prior live run:** [#51868996482](https://github.com/mojtaba-arvin/ghif/actions/runs/51868996482) passed 50/50 applicable cases per adapter on Ghif runtime baseline `563800a43ee444e0824048236b57d682ed8320eb`, but used the previous contract pin `bcb7104f5fbdfa8847418cbb7a284bf3f0d7e119`; it does **not** prove ERR-001. The post-pin exact-main run is tracked in GHIF Issues #99/#109 and will be recorded here after Gateway dispatch.
- The 50 applicable draft.7 adapter cases are AUTH-001..003, SESS-001..002, DEV-001..010, IDEM-001..002 (with live-only ERR-001 assertion), PAGE-001..002, DEL-001..002, UP-001..011, COMP-001..002, DL-001..010, SIZE-001 and ACCDEL-001..005. ERR-001 is asserted during the IDEM-002 conflict flow and does not increase the 50-case count.
- This workflow does not execute the full IDN-001..014, DUR-001..015 or CRY-001..016 security profiles. These remain separate acceptance gates.
- Disposable adapter success does not establish stable-v1 approval, provider-side erasure, off-host backup expiry, Object Lock, production RPO/RTO, production alert delivery or operator evidence.



## Safety model

- Every run creates a fresh PostgreSQL service and MinIO container.
- Four isolated test users, devices and sessions are created by the fixture helper. Two subjects are reserved for Kotlin and two for Swift because each adapter performs destructive deletion checks.
- Access-token signing keys, peppers, tombstone keys, cursor keys and MinIO credentials are generated per run. No repository secrets or production credentials are used.
- Both adapters run with live-server, mutating-conformance and disposable-identity flags enabled.
- The API base URL includes Ghif's `/remote-vault` mount prefix.
- PostgreSQL and MinIO are destroyed with the GitHub-hosted runner. The workflow never connects to an external provider or production bucket.

## Coverage and non-claims

The workflow validates the real Ghif HTTP boundary, authentication, tenant isolation, upload/finalize, media Range/If-Range/Content-Digest, recording deletion and account-deletion projections. The currently exercised 50 cases per adapter are AUTH-001..003, SESS-001..002, DEV-001..010, IDEM-001..002 (with live-only ERR-001 assertion), PAGE-001..002, DEL-001..002, UP-001..011, COMP-001..002, DL-001..010, SIZE-001 and ACCDEL-001..005.

This workflow does **not** execute the full IDN-001..014, DUR-001..015 or CRY-001..016 security profiles. It does not claim Deepgram/provider erasure, off-host backup expiry, Object Lock, production RPO/RTO, production alert delivery or operator evidence. Those remain separate acceptance gates. Disposable adapter success is not Production Acceptance.


Historical immutable inputs for run #49063167533: PostgreSQL `postgres@sha256:3267c505060a0052e5aa6e5175a7b41ab6b04da2f8c4540fc6e98a37210aa2d3`; MinIO `ghcr.io/coollabsio/minio@sha256:69b55a1c1c5dc285ce04db96689f5b2102317fc77a50680a1874ca6efd1c87f9`; Swift `swift:6.0.3-jammy@sha256:ae8eacc602559b7060d5aabdfcdf69f79a9fcaac778162ec1be291b71c018331`; Kotlin compiler archive SHA-256 `eed3e0c994d7588d27f74e80c5623a97118006d78ed2c5bb756af97903815a27`.
