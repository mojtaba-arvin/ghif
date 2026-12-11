# Live Remote Vault conformance against Ghif

The remote-vault-live-conformance workflow runs the pinned Kotlin and Swift Contract adapters against a disposable Ghif API, PostgreSQL and MinIO instance.

## Safety model

- Every run creates a fresh PostgreSQL service and MinIO container.
- Four isolated test users, devices and sessions are created by the fixture helper. Two subjects are reserved for Kotlin and two for Swift because each adapter performs destructive deletion checks.
- Access-token signing keys, peppers, tombstone keys, cursor keys and MinIO credentials are generated per run. No repository secrets or production credentials are used.
- Both adapters run with live-server, mutating-conformance and disposable-identity flags enabled.
- The API base URL includes Ghif's /remote-vault mount prefix.
- The contract checkout is pinned to merged Contract commit `5c4fb2ebce3857a9ade68f55ddb7852c0ed7d44d` (draft.7). Update this pin deliberately when the contract version changes.
- PostgreSQL and MinIO are destroyed with the GitHub-hosted runner. The workflow never connects to an external provider or production bucket.

The workflow validates the real Ghif HTTP boundary, authentication, tenant isolation, upload/finalize, media Range/If-Range/Content-Digest, recording deletion and account-deletion projections. It does not claim Deepgram erasure, off-host backup expiry, Object Lock or production operator evidence; those remain separate retention gates.
