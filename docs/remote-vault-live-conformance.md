# Live Remote Vault conformance against Ghif

The `remote-vault-live-conformance` workflow runs the pinned Kotlin and Swift Contract adapters against a disposable Ghif API, PostgreSQL and MinIO instance.

## Exact source and contract pins

- Current Ghif `main`: `ac48c04f4c96938c9f1991873163dc6c5bdb3b2e`.
- Current live workflow contract checkout: `6b92b8f024851b3b2f21fc0b773b1a1f25ec6af6` (`1.0.0-draft.7`).
- Current contract repository `main`: `f85f7e4f68b06c2f7be650a2b17c3de7fcd473dc`. Comparing the workflow pin to contract main shows only evidence-document and adapter-matrix changes; normative OpenAPI, spec, fixtures and adapter behavior are unchanged.
- The prior exact-main run [#49062202229](https://github.com/mojtaba-arvin/ghif/actions/runs/49062202229) passed 50/50 applicable Kotlin and 50/50 Swift cases on source-equivalent Ghif SHA `e27d86066af6ee774d094bef44f69a72dec32880`. Current main `ac48c04f4c96938c9f1991873163dc6c5bdb3b2e` is a documentation-only successor. A fresh exact-current-main dispatch is [#49063167533](https://github.com/mojtaba-arvin/ghif/actions/runs/49063167533) and is pending completion.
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
