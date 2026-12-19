# Remote Vault DUR-001..015 durability conformance matrix

**Normative profile:** Remote Vault Contract `docs/security/DURABILITY_PROFILE.md`  
**Pinned contract revision:** `50d1631c1ba7b5206ca6cb171bbf12508eef1383`  
**Execution workflow:** `.github/workflows/durability-conformance.yml`  
**Database:** PostgreSQL 17.2 multi-platform image, pinned by index digest  
`postgres@sha256:3267c505060a0052e5aa6e5175a7b41ab6b04da2f8c4540fc6e98a37210aa2d3`  
**Object store:** MinIO pinned by digest  
`ghcr.io/coollabsio/minio@sha256:69b55a1c1c5dc285ce04db96689f5b2102317fc77a50680a1874ca6efd1c87f9`

The dedicated workflow runs the actual Ghif integration tests against disposable PostgreSQL and MinIO. It checks out the immutable contract revision, uses `go test -race`, records the exact source and contract SHAs, verifies the PostgreSQL image's repository digest, and emits one PASS/FAIL/SKIP result for every normative DUR vector. A skipped vector fails the workflow; a successful package-level compile or unrelated adapter regression run is not counted as a DUR vector pass.

| Vector | Executable test | Persistence boundary exercised |
|---|---|---|
| DUR-001 | `TestComposeDurabilityDUR001LostPartResponseAndRetry` | Lost successful part response; retry returns the durable receipt. |
| DUR-002 | `TestComposeDurabilityDUR002ConcurrentIdenticalPartPuts` | Concurrent identical writes converge on one durable part/object. |
| DUR-003 | `TestComposeDurabilityDUR003ConcurrentDifferentPartPayloadsHaveSingleWinner` | Conflicting writes have one winner; loser cannot overwrite accepted bytes. |
| DUR-004 | `TestComposeUploadPartProcessCrashRecovery/DUR-004-object-written-before-receipt` | Process exits after object write but before receipt commit; restart reconciles orphan. |
| DUR-005 | `TestComposeUploadPartProcessCrashRecovery/DUR-005-receipt-committed-before-response` | Process exits after receipt commit; restart preserves and replays acknowledgement. |
| DUR-006 | `TestComposeFinalizeProcessCrashRecovery/DUR-006-crash-after-finalize-claim` | Restart recovers an interrupted finalization claim. |
| DUR-007 | `TestComposeFinalizeProcessCrashRecovery/DUR-007-crash-after-final-object-write` | Restart adopts/verifies the final object written before metadata publication. |
| DUR-008 | `TestComposeFinalizeProcessCrashRecovery/DUR-008-crash-after-finalize-commit` | Committed finalization remains stable after process exit. |
| DUR-009 | `TestComposeCleanupProcessCrashRecovery/DUR-009-crash-after-cleanup-claim` | Restart resumes a claimed cleanup job. |
| DUR-010 | `TestComposeCleanupProcessCrashRecovery/DUR-010-crash-after-object-delete`; `.../DUR-010-crash-after-cleanup-commit` | Object deletion and cleanup commit are idempotently recovered. |
| DUR-011 | `TestComposeDatabaseAcknowledgementFailureNeverReturnsSuccess` | Failed metadata acknowledgement never returns success; retry reconciles staging. |
| DUR-012 | `TestComposeIdempotencyCrashRestartRecovery` | Reusing an idempotency key with changed payload conflicts after restart. |
| DUR-013 | `TestComposeIdempotencyCrashRestartRecovery` | Same idempotency request after restart returns the original resource identity. |
| DUR-014 | `TestComposePerUserStagedQuotaSerializesConcurrentDevices` | Concurrent device reservations cannot exceed the durable per-user quota. |
| DUR-015 | `TestComposeUploadPartSlowBodyTimeoutAndCleanup` | Bounded streaming timeout does not acknowledge incomplete data and schedules cleanup. |

## Acceptance boundaries

A successful run proves these implementation vectors only against the pinned disposable PostgreSQL + MinIO profile at the exact recorded Ghif SHA. It does not prove production RPO/RTO, a production object-store durability class, off-host backup expiry, provider-side erasure, legal-hold operations, or independent Remote Vault Contract #19 acceptance. Those remain separate release gates.

The workflow's PASS counts must not be interpreted as production acceptance. Contract #19 stays open until the independent contract review and deployment-owned durability evidence are complete.
