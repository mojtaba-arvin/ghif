# Remote Vault Contract integration

**Status:** opt-in GHIF adapter in progress; full contract conformance is not claimed.  
**Implementation baseline:** `main` at `6f7fab54e0999f7453c888f9651d5ec28c79d3bf` (2026-12-06); implementation is proposed on `feat/issue-108-109-remote-vault-completion`.  
**Normative upstream snapshot:** [mojtaba-arvin/remote-vault-contract](https://github.com/mojtaba-arvin/remote-vault-contract), version `1.0.0-draft.7`, exact merge commit `a38ebb1007091a7406fea547dfaa8468f66e6d89`.

## Contract source and versioning

The standalone `remote-vault-contract` repository now exists. Its current main snapshot identifies itself as `1.0.0-draft.7`; it is still a draft, not a stable v1 contract.

For implementation and conformance work, use the exact upstream commit above rather than following the upstream `main` branch implicitly. The `spec/v1.md`, `openapi/v1.yaml`, fixtures, and conformance cases in that repository are the normative snapshot for this pin. The copies retained under this GHIF proposal directory are historical proposal material and may lag; they must not silently override the pinned upstream source.

Any contract-version change must be an explicit compatibility review: record the old and new exact commits, identify endpoint/schema/error changes, update the adapter and fixtures, and rerun the applicable conformance tests. Do not describe this draft as a stable public API or claim full conformance while required operations and vectors remain incomplete.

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

Upload and deletion routes are mounted by the proposed implementation branch. The completion operation binds one upload session to a durable, hashed idempotency key; retries with that key resume the same operation and a different key is rejected. Recording deletion status is derived from the durable recording state, cleanup ledger, provider-job references, and active retention-hold register. A provider job with an accepted/attempted external operation remains `pending` after local object cleanup until a provider erasure receipt can be verified; an active hold remains `retention_exception`. The `deletion_id` is the opaque recording ID; it reveals no storage identifiers.

## Known conformance gaps

1. **Shared conformance vectors:** execute the pinned upstream draft.4 Go/Kotlin/Swift vectors against the adapter and verify exact request/response/error envelopes. Local copies of fixtures are not evidence that the shared suite passed.
2. **Upload lifecycle evidence (#108):** retain the successful complete/replay, typed conflict, cross-user and full-object verification tests; add the remaining expiry, cancellation, restart/recovery and end-to-end lifecycle vectors against disposable PostgreSQL/MinIO.
3. **Deletion lifecycle evidence (#109):** recording deletion status, stable subject-scoped keyset pagination, account deletion receipt projection and idempotency-key binding are implemented in incremental slices. Run the shared deletion/pagination/error vectors and restart/reconciliation coverage.
4. **Provider/backup boundary:** account and recording deletion remain pending while local cleanup or provider erasure is outstanding. Backup-retention evidence is not represented by a fabricated zero; provider-side erasure and backup expiry remain tracked by Ghif #68 and VoxPipe.
5. **Cross-client parity:** the standalone contract's Go/Kotlin/Swift vectors remain the shared behavioral reference. GHIF's Go adapter can claim only the cases it actually executes.

The current implementation work is tracked in [Issue #99](https://github.com/mojtaba-arvin/ghif/issues/99), resumable upload work in [Issue #108](https://github.com/mojtaba-arvin/ghif/issues/108), and deletion/pagination/error projections in [Issue #109](https://github.com/mojtaba-arvin/ghif/issues/109). The incomplete legacy branch `feat/issue-108-remote-vault-part-transfer` is not a release or conformance artifact.

## Release and safety boundary

- Keep the optional adapter disabled by default.
- Do not expose it without authenticated subject/tenant binding and the required storage configuration.
- Do not claim draft.7 conformance until the missing completion operation, exact error semantics, shared vectors, and lifecycle integration tests pass.
- Do not change the upstream contract from this repository. Contract changes belong in `remote-vault-contract` and must be adopted here through an explicit pinned-version review.


## Upstream draft.7 adoption — 2026-12-08

The adapter now targets Remote Vault contract version 1.0.0-draft.7, merged upstream at a38ebb1007091a7406fea547dfaa8468f66e6d89. The deletion projection's required nullable backup_retention_pending is intentionally null until Ghif has an authoritative durable backup-retention inventory. It must not be changed to zero to make deletion appear complete.

Ghif PR [#150](https://github.com/mojtaba-arvin/ghif/pull/150) merged AES-256-GCM cursor protection to `main`: version/key ID authenticated as associated data, subject and page-size/filter binding, stable keyset position, issue time, 15-minute expiry, bounded active/previous key overlap and safe same-scope replay. The adapter remains opt-in/default-off. The remaining #20/#109 work is exact shared CRY/PAGE/DEL/ERR live-vector execution, operational key-retention/compromise evidence, and deletion/restart reconciliation; do not describe the merged cursor code as full contract acceptance.


## Lifecycle acceptance update — 2026-12-08

Ghif PR #147 merged as c96300b705e80df244ba75e17b2138f4c1badeff. The merged Compose integration tests now exercise PostgreSQL/MinIO upload-part restart recovery, final-object crash-window recovery, cleanup lease reclamation after object deletion, and cancellation/finalize serialization. This is local runtime evidence only; it does not establish off-host backup expiry or provider-side erasure.
