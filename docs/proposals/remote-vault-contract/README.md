# Remote Vault Contract integration

**Status:** opt-in GHIF adapter in progress; full contract conformance is not claimed.  
**Current implementation baseline:** Ghif `main` at `ac48c04f4c96938c9f1991873163dc6c5bdb3b2e` (2026-12-13); the adapter routes, identity, upload/finalize, deletion projections and security slices are merged. PR #254 is a documentation-only successor to source-tested SHA `e27d86066af6ee774d094bef44f69a72dec32880`.  
**Historical vendored snapshot:** [mojtaba-arvin/remote-vault-contract](https://github.com/mojtaba-arvin/remote-vault-contract), version `1.0.0-draft.7`, exact merge commit `a38ebb1007091a7406fea547dfaa8468f66e6d89`.  
**Current live-conformance workflow pin:** `6b92b8f024851b3b2f21fc0b773b1a1f25ec6af6` (`1.0.0-draft.7`); current upstream contract main is `f85f7e4f68b06c2f7be650a2b17c3de7fcd473dc`. The difference from the workflow pin is evidence documentation and the adapter matrix only; normative OpenAPI/spec/fixtures/adapters are unchanged.

## Contract source and versioning

The standalone `remote-vault-contract` repository now exists. Its current main snapshot identifies itself as `1.0.0-draft.7`; it is still a draft, not a stable v1 contract.

For implementation and conformance work, use the current workflow pin `6b92b8f024851b3b2f21fc0b773b1a1f25ec6af6` rather than following upstream `main` implicitly. The `spec/v1.md`, `openapi/v1.yaml`, fixtures and conformance cases at that exact commit are the normative source for the live run. The copies retained under this GHIF proposal directory are historical proposal material at the vendored snapshot above; they may lag and must not silently override the pinned upstream source.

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

Upload and deletion routes are mounted on current `main` behind the default-off opt-in flag. The completion operation binds one upload session to a durable, hashed idempotency key; retries with that key resume the same operation and a different key is rejected. Recording deletion status is derived from the durable recording state, cleanup ledger, provider-job references and active retention-hold register. A provider job with an accepted/attempted external operation remains `pending` after local object cleanup until a provider erasure receipt can be verified; an active hold remains `retention_exception`. The `deletion_id` is the opaque recording ID; it reveals no storage identifiers.

## Known conformance gaps

1. **Shared conformance vectors:** exact-main run [#49062202229](https://github.com/mojtaba-arvin/ghif/actions/runs/49062202229) passed 50/50 applicable cases in each Kotlin and Swift adapter on source-tested Ghif SHA `e27d86066af6ee774d094bef44f69a72dec32880`, using four disposable identities and disposable PostgreSQL/MinIO. It does not execute IDN-001..014, DUR-001..015 or CRY-001..016; current main `ac48c04f4c96938c9f1991873163dc6c5bdb3b2e` is a docs-only successor and a fresh exact-main run is pending via Gateway #4771.
2. **Identity/security profile (#192):** strict `at+jwt`, issuer/audience/scopes and bounded local-key overlap are implemented. The complete IDN-001..014 matrix and independent acceptance of the out-of-band local-key-set trust model (or trusted JWKS discovery/cache/outage behavior) remain outstanding.
3. **Durability profile (#194):** executable DUR-001..015 implementation slices exist, including hard process-exit/restart, idempotency, quota-race and bounded streaming tests on disposable PostgreSQL/MinIO. A complete shared DUR-001..015 vector report against the exact current main/contract/image provenance and production RPO/RTO remain outstanding.
4. **Receipt/cursor cryptography (#193):** cursor AES-GCM rotation, HMAC receipt digests/keyring and per-IP/per-receipt/per-network/global abuse controls, adaptive throttling, distributed-guessing signals and pseudonymous bounded security events are implemented. CRY-001..016, canonical/cross-context receipt behavior, digest-at-rest, log redaction, external alert delivery/runbooks and operational key custody/retirement/compromise drills remain outstanding.
5. **Provider/backup boundary:** account and recording deletion remain pending while provider erasure or backup retention is outstanding. Backup-retention evidence is not represented by a fabricated zero; authoritative provider-side deletion receipts and elapsed off-host backup expiry remain tracked by Ghif #68 and VoxPipe #327/#362.
6. **Cross-client parity:** the 50-case live suite proves only its listed applicable cases; the full identity/durability/cryptography profiles and remaining deletion/error cases must be mapped and executed before full draft.7 conformance can be claimed.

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


## Current exact-main evidence — 2026-12-13

The workflow `remote-vault-live-conformance.yml` is pinned to contract commit `6b92b8f024851b3b2f21fc0b773b1a1f25ec6af6` (`1.0.0-draft.7`). Current contract main `f85f7e4f68b06c2f7be650a2b17c3de7fcd473dc` differs from that pin only in evidence documentation and the adapter matrix.

The last completed exact-main live run is [#49062202229](https://github.com/mojtaba-arvin/ghif/actions/runs/49062202229) on Ghif `e27d86066af6ee774d094bef44f69a72dec32880`, passing 50/50 applicable Kotlin and 50/50 Swift cases. Ghif current main is now `ac48c04f4c96938c9f1991873163dc6c5bdb3b2e`, a documentation-only successor; a fresh exact-main run is queued through Gateway request [#4771](https://github.com/mojtaba-arvin/github-agent-gateway/issues/4771). The adapter remains opt-in and no production acceptance is claimed.
