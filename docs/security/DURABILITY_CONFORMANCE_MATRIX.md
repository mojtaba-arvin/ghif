# Remote Vault DUR-001..015 durability conformance matrix

**Normative profile:** Remote Vault Contract `docs/security/DURABILITY_PROFILE.md`
**Pinned contract revision:** `16349836ffecf0a3c4af962d319d527879f52821`
**Execution workflow:** `.github/workflows/durability-conformance.yml`
**Database:** PostgreSQL 17.2 multi-platform image, pinned by index digest
`postgres@sha256:3267c505060a0052e5aa6e5175a7b41ab6b04da2f8c4540fc6e98a37210aa2d3`
**Object store:** MinIO pinned by digest
`ghcr.io/coollabsio/minio@sha256:69b55a1c1c5dc285ce04db96689f5b2102317fc77a50680a1874ca6efd1c87f9`

The dedicated workflow runs the actual Ghif integration tests against disposable PostgreSQL and MinIO. It checks out the immutable contract revision, uses `go test -race`, records the exact source and contract SHAs, verifies the PostgreSQL image's repository digest, and emits one PASS/FAIL/SKIP result for every normative DUR vector. A skipped vector fails the workflow; a successful package-level compile or unrelated adapter regression run is not counted as a DUR vector pass.

## Latest exact-main evidence — 2026-12-26

[Gateway-dispatched run #51871365033](https://github.com/mojtaba-arvin/ghif/actions/runs/51871365033) executed this workflow on protected `main` at Ghif source SHA `d15d4a4dc21cde2db852b2766e47a1d35f718764`, with Remote Vault Contract profile SHA `16349836ffecf0a3c4af962d319d527879f52821`.

- **Result:** 15 PASS, 0 FAIL, 0 SKIP.
- **PostgreSQL:** `postgres@sha256:3267c505060a0052e5aa6e5175a7b41ab6b04da2f8c4540fc6e98a37210aa2d3`.
- **MinIO:** `ghcr.io/coollabsio/minio@sha256:69b55a1c1c5dc285ce04db96689f5b2102317fc77a50680a1874ca6efd1c87f9`.
- Gateway request: [#16723](https://github.com/mojtaba-arvin/github-agent-gateway/issues/16723); dispatch and target-run readback succeeded.

This is exact-main disposable integration evidence for all 15 vectors. It does not substitute for production RPO/RTO, off-host backup expiry, provider-side erasure, legal-hold operations or independent contract #19 acceptance.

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
