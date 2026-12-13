# Live Remote Vault conformance against Ghif

The `remote-vault-live-conformance` workflow runs the pinned Kotlin and Swift Contract adapters against a disposable Ghif API, PostgreSQL and MinIO instance.

## Exact source and contract pins

- Current Ghif `main`: `ac48c04f4c96938c9f1991873163dc6c5bdb3b2e`.
- Current live workflow contract checkout: `6b92b8f024851b3b2f21fc0b773b1a1f25ec6af6` (`1.0.0-draft.7`).
- Contract repository `main` after evidence-sync PRs #134/#135: `ac124c56a31a6602ec4c7db9b0ad9b2cee98f749`. The workflow pin `6b92b8f024851b3b2f21fc0b773b1a1f25ec6af6` remains `1.0.0-draft.7`; the difference is documentation only, with normative OpenAPI, spec, fixtures and adapter behavior unchanged.
- Exact-current-main run [#49063167533](https://github.com/mojtaba-arvin/ghif/actions/runs/49063167533) passed on Ghif `main` SHA `ac48c04f4c96938c9f1991873163dc6c5bdb3b2e`: Kotlin 50/50 and Swift 50/50 applicable cases, four disposable identities, pinned PostgreSQL/MinIO/Swift/Kotlin inputs, and successful cleanup. The preceding run [#49062202229](https://github.com/mojtaba-arvin/ghif/actions/runs/49062202229) passed the same 50/50 cases on parent SHA `e27d86066af6ee774d094bef44f69a72dec32880`.
- Update the contract checkout pin deliberately when the normative contract version or behavior changes. Do not silently replace the immutable SHA with a moving branch.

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
