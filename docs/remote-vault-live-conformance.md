# Live Remote Vault conformance against Ghif

The `remote-vault-live-conformance` workflow runs the pinned Kotlin and Swift contract adapters against a disposable Ghif API, PostgreSQL and MinIO instance.

## Current source and contract pins — 2026-12-26

- **Exact Ghif audit source:** `b71fdaa30412bf0d91060aea73b379dd92a482bb` (PR #522 merge commit).
- **Workflow contract checkout:** `.github/workflows/remote-vault-live-conformance.yml` pins `mojtaba-arvin/remote-vault-contract@f9fc659463fcb74f7b961c25001e2af9cd2acf93`, contract version `1.0.0-draft.7`. This is the current upstream contract `main` commit at the time of this audit and includes PR #180's shared ERR-001 assertions plus PR #181's Swift nested-error decoder correction. The earlier `bc292a9d0633d8869b6d96b454bb371d8b5c0e2c` pin predates PR #181 and is not the workflow's current pin.
- **Latest exact-main evidence:** [run #51874794823](https://github.com/mojtaba-arvin/ghif/actions/runs/51874794823) was dispatched against exact Ghif source SHA `b71fdaa30412bf0d91060aea73b379dd92a482bb` and completed successfully. Its job, “Kotlin and Swift adapters against disposable Ghif”, concluded `success`.
- **Previous exact-main evidence:** [run #51874128413](https://github.com/mojtaba-arvin/ghif/actions/runs/51874128413) passed on the preceding main SHA `92d5eae070adaa0dca77310676aa305cfb54d34d`; it is superseded by #51874794823 for current-source status.
- The 50 applicable draft.7 adapter cases are AUTH-001..003, SESS-001..002, DEV-001..010, IDEM-001..002 (with live-only ERR-001 assertion), PAGE-001..002, DEL-001..002, UP-001..011, COMP-001..002, DL-001..010, SIZE-001 and ACCDEL-001..005. ERR-001 is asserted during the IDEM-002 conflict flow and does not increase the 50-case count.
- This workflow does not execute the full IDN-001..014, DUR-001..015 or CRY-001..016 security profiles. Those are separate acceptance gates.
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
