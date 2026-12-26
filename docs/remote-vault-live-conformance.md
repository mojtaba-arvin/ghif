# Live Remote Vault conformance against Ghif

The `remote-vault-live-conformance` workflow runs the pinned Kotlin and Swift contract adapters against a disposable Ghif API, PostgreSQL and MinIO instance.

## Current runtime source and contract pins — 2026-12-26

- **Last runtime-source baseline:** protected-main runtime tree `338e923a25a8cacd281a23bb6708964d921cbede`. Documentation-only PR #526 merged on top as `6381023ff2233567c72f0bdf5a2efd7cdfa8a65e`; it did not change runtime code.
- **Workflow contract checkout:** `.github/workflows/remote-vault-live-conformance.yml` pins `mojtaba-arvin/remote-vault-contract@f9fc659463fcb74f7b961c25001e2af9cd2acf93`, contract version `1.0.0-draft.7`. This immutable commit includes PR #180's shared ERR-001 assertions plus PR #181's Swift nested-error decoder correction. The earlier `bc292a9d0633d8869b6d96b454bb371d8b5c0e2c` pin predates PR #181 and is not the workflow's current pin.
- **Latest exact-runtime-baseline evidence:** [run #51904531503](https://github.com/mojtaba-arvin/ghif/actions/runs/51904531503) completed successfully against exact Ghif source SHA `338e923a25a8cacd281a23bb6708964d921cbede`. Its single job, “Kotlin and Swift adapters against disposable Ghif”, concluded `success`. Subsequent PR #526 and documentation follow-ups changed only documentation, not the runtime tree.
- **Adapter results:** both Kotlin and Swift passed AUTH-001..003, SESS-001..002, DEV-001..010, IDEM-001/002, PAGE-001/002, ERR-001, DEL-001/002, UP-001..011, COMP-001/002, DL-001..010, SIZE-001 and ACCDEL-001..005. Both CRY-016 application-log canaries passed. ERR-001 is asserted during the IDEM-002 conflict flow and does not increase the 50-case count.
- **Separate exact-runtime-baseline security profiles:** IDN-001..014 passed in [run #51904356811](https://github.com/mojtaba-arvin/ghif/actions/runs/51904356811); DUR-001..015 passed 15/15 in [run #51904317620](https://github.com/mojtaba-arvin/ghif/actions/runs/51904317620); CRY-001..016 passed 16/16 in [run #51904440405](https://github.com/mojtaba-arvin/ghif/actions/runs/51904440405). All three use exact source SHA `338e923a25a8cacd281a23bb6708964d921cbede`.
- Disposable adapter success does not establish stable-v1 approval, provider-side erasure, off-host backup expiry, Object Lock, production RPO/RTO, production alert delivery, key custody/compromise operations, or operator evidence.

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
