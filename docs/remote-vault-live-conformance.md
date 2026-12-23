# Live Remote Vault conformance against Ghif

The `remote-vault-live-conformance` workflow runs the pinned Kotlin and Swift Contract adapters against a disposable Ghif API, PostgreSQL and MinIO instance.

## Current source and contract pins — 2026-12-23

- **GHif main at this audit:** `943d68ca9cbeb0dbafea85650a5182785af56b0d`. The current runtime implementation baseline is the merged OTP remediation commit `e51dcce7bc2ecca837ee46630c2369e952e59877` from PR [#435](https://github.com/mojtaba-arvin/ghif/pull/435); subsequent GHif main changes through this audit are documentation-only. Do not treat a documentation SHA as a new runtime build.
- **Live workflow contract checkout:** the actual workflow `.github/workflows/remote-vault-live-conformance.yml` pins `mojtaba-arvin/remote-vault-contract@f5b780e1542ae781812fc6e2b9c456aecd7fc825`, whose contract version is `1.0.0-draft.7`. This replaces the stale `6b92b8f024851b3b2f21fc0b773b1a1f25ec6af6` pin previously recorded in this document. Never infer the pin from the contract repository's moving default branch.
- **Contract repository current main:** the latest live read at this audit is `e1042c01ae0787dc93c958e5cb75b64c9fdb7758`; its README still identifies the contract as `1.0.0-draft.7`, not stable v1. The workflow intentionally remains pinned to the reviewed immutable `f5b780...` revision. Do not advance the consumer pin merely because contract main moved; compare normative OpenAPI/spec/fixtures/adapter changes and complete the consumer compatibility review first.
- **Latest passing Kotlin/Swift live adapter run:** [#50661559032](https://github.com/mojtaba-arvin/ghif/actions/runs/50661559032) completed successfully on exact PR #435 head `d077c9dc3607a384d5e5a640d0a011fec0b8ce97`. The Kotlin adapter and Swift adapter steps both passed; four disposable authenticated subjects were created, disposable services were cleaned up, and no diagnostic failure path was taken. PR #435 merged the tested runtime source as `e51dcce7bc2ecca837ee46630c2369e952e59877`. This is exact PR-head evidence for the merged runtime baseline, **not** a newly dispatched exact-current-main run.
- **Older exact-current-main evidence:** run [#49063167533](https://github.com/mojtaba-arvin/ghif/actions/runs/49063167533) passed Kotlin 50/50 and Swift 50/50 applicable cases on the older GHif main SHA `ac48c04f4c96938c9f1991873163dc6c5bdb3b2e`. It remains historical and must not be presented as a run on today's main.
- Update the contract checkout pin deliberately when normative contract behavior changes. Record the exact new contract SHA, version, compatibility analysis, and resulting adapter evidence in the same reviewed PR.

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
