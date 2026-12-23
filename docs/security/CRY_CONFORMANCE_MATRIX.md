# CRY-001..016 implementation evidence matrix

This matrix maps the receipt/cursor security profile to automated Ghif tests. It is an implementation-evidence index, **not** production security acceptance or stable-v1 approval.

## Evidence boundary

- Normative vector manifest: `mojtaba-arvin/remote-vault-contract` commit `f5b780e1542ae781812fc6e2b9c456aecd7fc825`, `fixtures/receipt-cursor-vectors.json`.
- The contract fixture identifies itself as `synthetic-test-vector-manifest` with `execution_status: specification-only`; it defines scenarios but is not itself an executable test runner.
- Ghif's live conformance workflow runs the Kotlin and Swift adapters against a disposable Ghif/PostgreSQL/MinIO stack. Those adapters exercise the account-deletion and pagination flows, but do not emit CRY vector IDs or claim CRY-001..016 acceptance.
- The targeted Go integration tests below use disposable PostgreSQL and the real Ghif service/repository code. The live workflow records the exact Ghif SHA, contract SHA and immutable image digests in its run summary.

## Vector mapping

| Vector | Go implementation evidence | Status | Boundary / remaining evidence |
|---|---|---|---|
| CRY-001 | `TestRemoteVaultAccountDeletionStoresOnlyKeyedReceiptDigest` | PASS | Verifies HMAC-SHA-256 digest, key ID/version and absence of raw receipt bytes in the persisted value. |
| CRY-002 | `TestRemoteVaultCRY002CRY003ReceiptCanonicalEncoding` | PASS | Rejects padding, invalid alphabet and non-canonical base64url. |
| CRY-003 | `TestRemoteVaultCRY002CRY003ReceiptCanonicalEncoding` | PASS | Rejects decoded receipt lengths other than 32 bytes without creating a deletion operation. |
| CRY-004 | `TestRemoteVaultInvalidReceiptResponsesAreUniformAndRateLimited`; `TestRemoteVaultDeletionReceiptTamperingFailsClosed` | PASS | Malformed, unknown and tampered canonical receipts fail closed with the same external 401 boundary. |
| CRY-005 | `TestRemoteVaultDeletionReceiptCannotBeReboundAcrossSubjects`; `TestRemoteVaultDeletionReceiptConcurrentReuseHasSingleOwner` | PASS | Cross-subject reuse does not mutate the second account; concurrent reuse has one owner. |
| CRY-006 | `TestRemoteVaultReceiptRateLimitsUseHMACBuckets`; `TestRemoteVaultStatusRateLimitEnforcesNetworkBucket`; `TestRemoteVaultStatusRateLimitEnforcesGlobalBucket`; `TestRemoteVaultInvalidReceiptRateLimitEnforcesNetworkAndGlobalBuckets`; `TestRemoteVaultInvalidReceiptDetectsDistributedGuessing`; `TestRemoteVaultInvalidReceiptAdaptiveThrottleEscalates` | PASS | Covers receipt/IP/network/global buckets, distributed guessing and adaptive throttling. External alert delivery and tested operator runbooks remain separate operational gates. |
| CRY-007 | `TestRemoteVaultReceiptKeyRotationPreservesExistingReceipts` | PASS | Existing receipts verify during configured overlap; newly issued receipts use the active key. |
| CRY-008 | `TestRemoteVaultReceiptKeyRotationPreservesExistingReceipts` | PARTIAL | Retired keys fail closed. An end-to-end compromise incident, auditable retirement event, alert delivery and operator drill remain unproven. |
| CRY-009 | `TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation` | PASS | Tampered authenticated cursor payloads are rejected before page data is returned. |
| CRY-010 | `TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation`; `TestMetadataCursorRejectsImplausibleFutureIssuedAt` | PASS | Covers expiry and implausible future issue times. |
| CRY-011 | `TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation` | PASS | Cursor continuation is bound to the authenticated subject. |
| CRY-012 | `TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation` | PASS | Page-size/query-scope changes are rejected. The current endpoint exposes no client-controlled sort/filter parameters; API major and limit are bound into the cursor scope/AAD. Extend the scope hash if those query dimensions are added. |
| CRY-013 | `TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation` | PASS | Previous cursor keys work during overlap; new cursors use the active key; retired keys fail closed. |
| CRY-014 | `TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation` | PASS | Unknown key IDs and non-canonical/malformed cursor encodings fail closed. |
| CRY-015 | `TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation` | PASS | Same-subject, same-query cursor replay is a stable continuation retry. |
| CRY-016 | `TestRemoteVaultSecurityLogsExcludeReceiptCursorAndClientAddress` | PARTIAL | Verifies the application security event omits raw receipt, cursor query and client IP and allows only the reviewed structured fields. Edge proxy/load-balancer log configuration remains externally owned and unverified. |

## Running the implementation matrix

`.github/workflows/receipt-cursor-conformance.yml` runs the targeted Go integration tests with `GHIF_TEST_DATABASE_URL` against an isolated PostgreSQL database and checks out the exact contract fixture commit above. `.github/workflows/remote-vault-live-conformance.yml` separately runs the Kotlin and Swift adapters against a disposable Ghif HTTP server; that adapter workflow does not execute CRY vector IDs. The Go tests are not production traffic and use synthetic receipts, cursors, identities and keys.

The PR/Actions run is the evidence record for actual pass/fail results. The workflow consumes `go test -json` output and emits one explicit PASS/FAIL/SKIP row for every CRY-001..016 mapping, plus `VECTOR_COUNTS pass=N fail=N skipped=N`; missing test events fail closed as SKIP. CRY-008 and CRY-016 rows preserve their external operator/edge-proxy acceptance boundaries even when the mapped Go implementation test passes. A skipped database-backed test is not a pass; the workflow must provide its disposable database URL.

## Remaining production gates

- CRY-008: operator-owned key custody, compromise response, auditable retirement and tested incident/alert runbooks.
- CRY-016: edge proxy/load-balancer redaction proof in the actual deployment configuration.
- Full CRY vector execution through Kotlin and Swift adapters with explicit vector IDs and per-vector pass/fail/skipped counts. The current adapter suite does not claim this.
- Exact-current-main and contract/image provenance must be recorded for each accepted live run.

Keep Ghif #193 and Remote Vault Contract #20 open until these remaining gates are evidenced. This matrix does not authorize receipt-key rotation in a production environment and does not imply stable-v1 approval.
