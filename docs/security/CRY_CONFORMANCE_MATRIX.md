# CRY-001..016 implementation evidence matrix

This matrix maps the receipt/cursor security profile to automated Ghif tests. It is an implementation-evidence index, **not** production security acceptance or stable-v1 approval.

## Evidence boundary

- Normative vector manifest: `mojtaba-arvin/remote-vault-contract` commit `f5b780e1542ae781812fc6e2b9c456aecd7fc825`, `fixtures/receipt-cursor-vectors.json`.
- The contract fixture identifies itself as `synthetic-test-vector-manifest` with `execution_status: specification-only`; it defines scenarios but is not itself an executable test runner.
- Ghif's live conformance workflow runs the Kotlin and Swift adapters against a disposable Ghif/PostgreSQL/MinIO stack. The adapters emit explicit IDs for client-applicable CRY-002/003/004/005/006/009/011/012/014/015 cases and export receipt/cursor canaries for CRY-016 application-log inspection. The adapter source is pinned to Remote Vault Contract commit `bcb7104f5fbdfa8847418cbb7a284bf3f0d7e119`. The Go suite remains authoritative for server-side cryptographic and key-operations cases.
- The targeted Go integration tests below use disposable PostgreSQL and the real Ghif service/repository code. The live workflow records the exact Ghif SHA, contract SHA and immutable image digests in its run summary.

## Vector mapping

| Vector | Go implementation evidence | Status | Boundary / remaining evidence |
|---|---|---|---|
| CRY-001 | `TestRemoteVaultAccountDeletionStoresOnlyKeyedReceiptDigest` | PASS | Verifies HMAC-SHA-256 digest, key ID/version and absence of raw receipt bytes in the persisted value. |
| CRY-002 | `TestRemoteVaultCRY002CRY003ReceiptCanonicalEncoding` | PASS | Rejects padding, invalid alphabet and non-canonical base64url. |
| CRY-003 | `TestRemoteVaultCRY002CRY003ReceiptCanonicalEncoding` | PASS | Rejects decoded receipt lengths other than 32 bytes without creating a deletion operation. |
| CRY-004 | `TestRemoteVaultInvalidReceiptResponsesAreUniformAndRateLimited`; `TestRemoteVaultDeletionReceiptTamperingFailsClosed` | PASS | Malformed, unknown and tampered canonical receipts fail closed with the same external 401 boundary. |
| CRY-005 | `TestRemoteVaultDeletionReceiptCannotBeReboundAcrossSubjects`; `TestRemoteVaultDeletionReceiptConcurrentReuseHasSingleOwner` | PASS | Cross-subject reuse does not mutate the second account; concurrent reuse has one owner. |
| CRY-006 | `TestRemoteVaultReceiptRateLimitsUseHMACBuckets`; `TestRemoteVaultStatusRateLimitEnforcesNetworkBucket`; `TestRemoteVaultStatusRateLimitEnforcesGlobalBucket`; `TestRemoteVaultInvalidReceiptRateLimitEnforcesNetworkAndGlobalBuckets`; `TestRemoteVaultInvalidReceiptDetectsDistributedGuessing`; `TestRemoteVaultInvalidReceiptAdaptiveThrottleEscalates` | PASS | Covers receipt/IP/network/global buckets, distributed guessing and adaptive throttling. Signed HTTPS webhook delivery, transactional outbox, bounded retries and the operator runbook are implemented; production destination configuration and live delivery proof remain operational gates. |
| CRY-007 | `TestRemoteVaultReceiptKeyRotationPreservesExistingReceipts` | PASS | Existing receipts verify during configured overlap; newly issued receipts use the active key. |
| CRY-008 | `TestRemoteVaultReceiptKeyRotationPreservesExistingReceipts`; `TestRemoteVaultSecurityAlertWebhookSignsSanitizedPayload`; `TestRemoteVaultSecurityAlertOutboxRetriesAndAcknowledges`; `TestRemoteVaultSecurityAlertDeliveryWorkerSendsAndAcknowledges`; `TestRemoteVaultSecurityAlertDeliveryEndToEndIncidentDrill` | PARTIAL | The new disposable-Postgres incident drill exercises the durable outbox, signed loopback receiver, accepted-but-503 response, stable event-ID/signature replay, receiver deduplication, retry and final outbox acknowledgement. Production key custody, actual destination delivery, auditable production retirement and the operator's real incident drill remain unproven. |
| CRY-009 | `TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation` | PASS | Tampered authenticated cursor payloads are rejected before page data is returned. |
| CRY-010 | `TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation`; `TestMetadataCursorRejectsImplausibleFutureIssuedAt` | PASS | Covers expiry and implausible future issue times. |
| CRY-011 | `TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation` | PASS | Cursor continuation is bound to the authenticated subject. |
| CRY-012 | `TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation` | PASS | Page-size/query-scope changes are rejected. The current endpoint exposes no client-controlled sort/filter parameters; API major and limit are bound into the cursor scope/AAD. Extend the scope hash if those query dimensions are added. |
| CRY-013 | `TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation` | PASS | Previous cursor keys work during overlap; new cursors use the active key; retired keys fail closed. |
| CRY-014 | `TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation` | PASS | Unknown key IDs and non-canonical/malformed cursor encodings fail closed. |
| CRY-015 | `TestMetadataCursorAEADIntegrityScopeExpiryAndKeyRotation` | PASS | Same-subject, same-query cursor replay is a stable continuation retry. |
| CRY-016 | `TestRemoteVaultSecurityLogsExcludeReceiptCursorAndClientAddress` | PARTIAL | Verifies the application security event omits raw receipt, cursor query and client IP and allows only the reviewed structured fields. Edge proxy/load-balancer log configuration remains externally owned and unverified. |

## Live adapter coverage

The Kotlin and Swift adapters now assert the client-visible CRY subset in disposable live-Ghif mode: CRY-002/003/004 (canonical receipt rejection and uniform errors), CRY-005 (cross-subject receipt non-rebinding), CRY-006 (invalid-receipt abuse throttling), CRY-009 (cursor ciphertext tampering), CRY-011 (cross-subject cursor scope), CRY-012 (page-size/query binding), CRY-014 (unknown cursor key ID), and CRY-015 (stable cursor replay). Both adapters emit a synthetic receipt and cursor canary; the GHif workflow fails if either value or 127.0.0.1 appears in the application log (CRY-016 application-log boundary).

CRY-001 (digest-at-rest), CRY-007/008 (receipt-key rotation and compromise/retirement), CRY-010 (expiry), and CRY-013 (cursor-key rotation) are server-side or key-operations scenarios. They remain covered by Go implementation tests and the operational acceptance gates; mobile HTTP adapters cannot validly prove those internal properties. CRY-016 edge proxy/load-balancer redaction remains external and is not inferred from the application-log check.

## Running the implementation matrix

`.github/workflows/receipt-cursor-conformance.yml` runs the targeted Go integration tests with `GHIF_TEST_DATABASE_URL` against an isolated PostgreSQL database and checks out the exact contract fixture commit above. `.github/workflows/remote-vault-live-conformance.yml` separately runs the Kotlin and Swift adapters against a disposable Ghif HTTP server. It now emits client-applicable CRY IDs and checks the raw receipt/cursor canaries plus loopback client address are absent from the Ghif application log. The Go tests are not production traffic and use synthetic receipts, cursors, identities and keys.

The PR/Actions run is the evidence record for actual pass/fail results. The workflow consumes `go test -json` output and emits one explicit PASS/FAIL/SKIP row for every CRY-001..016 mapping, plus `VECTOR_COUNTS pass=N fail=N skipped=N`; missing test events fail closed as SKIP. CRY-008 and CRY-016 rows preserve their external operator/edge-proxy acceptance boundaries even when the mapped Go implementation test passes. A skipped database-backed test is not a pass; the workflow must provide its disposable database URL.

## Remaining production gates

- CRY-008: operator-owned production key custody, compromise response, auditable retirement and a real production destination/incident drill. The CI incident-drill test is implementation evidence only.
- CRY-016: edge proxy/load-balancer redaction proof in the actual deployment configuration.
- Exact-current-main and contract/image provenance must be recorded for each accepted live run.

Keep Ghif #193 and Remote Vault Contract #20 open until these remaining gates are evidenced. This matrix does not authorize receipt-key rotation in a production environment and does not imply stable-v1 approval.
