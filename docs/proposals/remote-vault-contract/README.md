# Remote Vault Contract integration

**Status:** opt-in GHIF adapter; full contract conformance is not claimed.
**Current runtime implementation baseline:** `ca3bac746fd28566b8c4ec94a9407994fe6f8423` (trusted-JWKS PR #533; subsequent commits referenced here are documentation-only).
**Current contract version and live pin:** `1.0.0-draft.7`, exact upstream main/PR #180 merge `bc292a9d0633d8869b6d96b454bb371d8b5c0e2c`. PR #180 adds ERR-001 and live Kotlin/Swift assertions for HTTP 409 `IDEMPOTENCY_CONFLICT`, `retryable=false`, opaque `error.request_id` and parity with `X-Request-Id` when present. GHIF's live workflow now pins this exact commit; its exact-main consumer run is tracked by Issues #99/#109.
**Historical vendored snapshot:** [mojtaba-arvin/remote-vault-contract](https://github.com/mojtaba-arvin/remote-vault-contract), version `1.0.0-draft.7`, exact merge commit `a38ebb1007091a7406fea547dfaa8468f66e6d89`. The copies retained under this GHIF proposal directory are historical proposal material and must not silently override the pinned upstream source.

## Optional GHIF mount

The adapter is mounted below `/remote-vault`, so contract paths such as `/v1/session` are exposed as `/remote-vault/v1/session`.

- `GHIF_REMOTE_VAULT_API_ENABLED` defaults to `false`.
- Enabling the adapter requires `GHIF_AUTH_ENABLED=true`; configuration validation rejects enabling Remote Vault without authentication.
- The optional mount uses the Remote Vault identity projection and recording metadata/upload handlers. It does not create a second account, OTP, tenant, or storage system; GHIF's existing identity and recording services remain authoritative.
- Keep the flag disabled in default Compose/local installations unless an operator explicitly configures the required authentication and storage dependencies.

### Routes currently registered on GHIF main

| Contract path | Current GHIF implementation |
|---|---|
| `GET /v1/session`, `DELETE /v1/session` | Remote Vault session projection/logout |
| `GET /v1/devices`, `POST /v1/devices`, `DELETE /v1/devices/{deviceID}` | Authenticated device list/register/revoke projection |
| `POST /v1/recordings`, `GET /v1/recordings`, `GET /v1/recordings/{recordingID}` | Recording metadata projection |
| `POST /v1/recordings/{recordingID}/uploads` | Upload-session creation |
| `GET /v1/uploads/{uploadID}` | Upload-session and received-part projection |
| `PUT /v1/uploads/{uploadID}/parts/{partNumber}` | Part transfer with range/digest validation |
| `DELETE /v1/uploads/{uploadID}` | Upload cancellation |
| `POST /v1/uploads/{uploadID}/complete` | Durable completion-key reservation, full object verification and idempotent finalization |
| `DELETE /v1/recordings/{recordingID}` | Durable local deletion scheduling; returns deletion status |
| `GET /v1/recording-deletions/{deletionID}` | Subject/device-scoped local deletion status |
| `POST /v1/account/deletions` | Receipt-bound, idempotent account deletion request |
| `GET /v1/account/deletions/status` | Receipt-only account deletion polling after session revocation |

Account deletion responses expose the contract's aggregate local/provider/retention fields. Ghif currently has no durable backup-retention inventory, so `backup_retention_pending` is returned as `null` and state remains `backup_retention_pending`; it is never fabricated as zero or `completed`. This follows the merged draft.7 nullable-inventory rule: unknown backup inventory is null and never zero.

Upload and deletion routes are mounted on current `main` behind the default-off opt-in flag. The completion operation binds one upload session to a durable, hashed idempotency key; retries with that key resume the same operation and a different key is rejected. Recording deletion status is derived from the durable recording state, cleanup ledger, provider-job references and active retention-hold register. A provider job with an accepted/attempted external operation remains `pending` after local object cleanup until a provider erasure receipt can be verified; an active hold remains `retention_exception`. The `deletion_id` is the opaque recording ID; it reveals no storage identifiers.

## Remaining independent conformance and production acceptance gates

1. **Shared conformance vectors:** the GHif-owned draft.7 implementation suites now have exact-head evidence: IDN-001..014 passed in [#51936395739](https://github.com/mojtaba-arvin/ghif/actions/runs/51936395739), CRY-001..016 passed in [#51936395724](https://github.com/mojtaba-arvin/ghif/actions/runs/51936395724), and the complete DUR-001..015 disposable PostgreSQL/MinIO matrix passed 15/15 (0 FAIL, 0 SKIP) in [#51871365033](https://github.com/mojtaba-arvin/ghif/actions/runs/51871365033) on source `d15d4a4dc21cde2db852b2766e47a1d35f718764` with contract profile `16349836ffecf0a3c4af962d319d527879f52821`. Exact-head Kotlin/Swift adapter checks [#51936395730](https://github.com/mojtaba-arvin/ghif/actions/runs/51936395730) and local GHif+VoxPipe Product E2E [#51936395740](https://github.com/mojtaba-arvin/ghif/actions/runs/51936395740) also passed on PR #533 head `8d8de3183a07ed2e02e05fcbdaa2e76819d9ce3a`. These are disposable CI results, not independent stable-v1 or production approval.
2. **Identity/security profile (#192 / #534):** the trusted issuer-scoped JWKS implementation is merged in PR #533 and IDN-001..014 passed exact-head CI. #192 is closed as completed software work. Production issuer/key custody, replica rollout, measured cache freshness/revocation, tenant-membership configuration and emergency invalidation remain under #534 and Remote Vault gate #18.
3. **Durability profile (#194):** the complete GHif-owned DUR-001..015 disposable PostgreSQL/MinIO matrix passed 15/15 in run #51871365033 with exact source and immutable contract/service-image provenance recorded in #194. Independent Remote Vault Contract #19 acceptance, production storage guarantees, measured RPO/RTO, provider erasure and off-host backup expiry remain outstanding.
4. **Receipt/cursor cryptography (#193):** GHif-owned CRY-001..016 vectors passed exact-head CI in run #51936395724; the durable signed-webhook outbox, lease-based worker, bounded retries and operator runbook are merged in PR #516. Production key custody/overlap/retirement/compromise drills, a real alert destination and receiver receipt/incident drill, deployed edge-proxy redaction and independent contract review remain outstanding.
5. **Provider/backup boundary:** account and recording deletion remain pending while provider erasure or backup retention is outstanding. Backup-retention evidence is not represented by a fabricated zero; authoritative provider-side deletion receipts and elapsed off-host backup expiry remain tracked by Ghif #68 and VoxPipe #327/#362.
6. **Cross-client parity and release boundary:** the exact PR #533 Kotlin/Swift adapter run #51936395730 and local GHif+VoxPipe Product E2E #51936395740 passed. Keep the adapter opt-in and do not claim stable-v1 until the independent Remote Vault contract/security gates and any remaining deletion/error acceptance are reviewed. Native iOS acceptance remains separate under GHif #306/#310; production/provider acceptance remains under #68/#91/#534.

The current implementation work is tracked in [Issue #99](https://github.com/mojtaba-arvin/ghif/issues/99), resumable upload work in [Issue #108](https://github.com/mojtaba-arvin/ghif/issues/108), and deletion/pagination/error projections in [Issue #109](https://github.com/mojtaba-arvin/ghif/issues/109). The incomplete legacy branch `feat/issue-108-remote-vault-part-transfer` is not a release or conformance artifact.

## Release and safety boundary

- Keep the optional adapter disabled by default.
- Do not expose it without authenticated subject/tenant binding and the required storage configuration.
- Do not claim full draft.7 conformance until all remaining IDN/DUR/CRY profile vectors, DEL-003/004 and error cases, and independent production acceptance are evidenced.
- Do not change the upstream contract from this repository. Contract changes belong in `remote-vault-contract` and must be adopted here through an explicit pinned-version review.


## Upstream draft.7 adoption — 2026-12-08

The adapter now targets Remote Vault contract version 1.0.0-draft.7, merged upstream at a38ebb1007091a7406fea547dfaa8468f66e6d89. The deletion projection's required nullable backup_retention_pending is intentionally null until Ghif has an authoritative durable backup-retention inventory. It must not be changed to zero to make deletion appear complete.

Ghif PR [#150](https://github.com/mojtaba-arvin/ghif/pull/150) merged AES-256-GCM cursor protection to `main`: version/key ID authenticated as associated data, subject and page-size/filter binding, stable keyset position, issue time, 15-minute expiry, bounded active/previous key overlap and safe same-scope replay. The adapter remains opt-in/default-off. The remaining #20/#109 work is exact shared CRY/PAGE/DEL/ERR live-vector execution, operational key-retention/compromise evidence, and deletion/restart reconciliation; do not describe the merged cursor code as full contract acceptance.


## Lifecycle acceptance update — 2026-12-08

Ghif PR #147 merged as c96300b705e80df244ba75e17b2138f4c1badeff. The merged Compose integration tests now exercise PostgreSQL/MinIO upload-part restart recovery, final-object crash-window recovery, cleanup lease reclamation after object deletion, and cancellation/finalize serialization. This is local runtime evidence only; it does not establish off-host backup expiry or provider-side erasure.


## Historical exact-main evidence — 2026-12-13 (superseded by docs/remote-vault-live-conformance.md)

The workflow `remote-vault-live-conformance.yml` is pinned to contract commit `6b92b8f024851b3b2f21fc0b773b1a1f25ec6af6` (`1.0.0-draft.7`). Contract main after evidence-sync PRs #134/#135 is `ac124c56a31a6602ec4c7db9b0ad9b2cee98f749`; it differs from that pin only in documentation, not normative OpenAPI/spec/fixtures/adapters.

The latest exact-current-main live run is [#49063167533](https://github.com/mojtaba-arvin/ghif/actions/runs/49063167533) on Ghif `ac48c04f4c96938c9f1991873163dc6c5bdb3b2e`, passing 50/50 applicable Kotlin and 50/50 Swift cases. The preceding source-equivalent parent run #49062202229 passed the same cases. The adapter remains opt-in and no production acceptance is claimed.
