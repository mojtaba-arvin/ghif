# Remote Vault Contract integration

**Status:** opt-in GHIF adapter in progress; full contract conformance is not claimed.  
**Implementation baseline:** `main` at `6f7fab54e0999f7453c888f9651d5ec28c79d3bf` (2026-12-06); implementation is proposed on `feat/issue-108-109-remote-vault-completion`.  
**Normative upstream snapshot:** [mojtaba-arvin/remote-vault-contract](https://github.com/mojtaba-arvin/remote-vault-contract), version `1.0.0-draft.4`, exact commit `2d4a6a08f0faf50f0530585bd2782a8bb4c57bcf`.

## Contract source and versioning

The standalone `remote-vault-contract` repository now exists. Its current main snapshot identifies itself as `1.0.0-draft.4`; it is still a draft, not a stable v1 contract.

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

Upload and deletion routes are mounted by the proposed implementation branch. The completion operation binds one upload session to a durable, hashed idempotency key; retries with that key resume the same operation and a different key is rejected. Recording deletion status is derived from the durable recording state, cleanup ledger, provider-job references, and active retention-hold register. A provider job with an accepted/attempted external operation remains `pending` after local object cleanup until a provider erasure receipt can be verified; an active hold remains `retention_exception`. The `deletion_id` is the opaque recording ID; it reveals no storage identifiers.

## Known conformance gaps

1. **Completion:** implement the contract's complete operation, including its required `Idempotency-Key`, durable replay behavior, missing-part handling, and full-object size/SHA-256 verification.
2. **Stable error mapping:** the implementation branch introduces distinct `PART_CONFLICT` and `IDEMPOTENCY_CONFLICT` domain errors; lifecycle conflicts and incomplete uploads map to `STATE_CONFLICT`. Size and unsupported-media failures map to `SIZE_LIMIT` and `UNSUPPORTED_MEDIA`. Unknown routes use the standard sanitized error envelope and request ID. Exact upstream vectors still need to run against the resulting PR head.
3. **Conformance vectors:** consume the pinned upstream fixtures/cases and verify exact request/response/error envelopes. A local copy of a fixture is not evidence that the shared contract suite has passed.
4. **Lifecycle/integration coverage:** the implementation branch adds missing-part completion replay, conflicting completion-key, cross-user completion, recording deletion status, cleanup completion, and repeated deletion tests. Exact-head CI and disposable PostgreSQL/MinIO integration tests remain authoritative; shared Go/Kotlin/Swift vectors, restart/recovery, expiry and full-object integrity coverage must all pass before claiming conformance.
5. **Cross-client parity:** the standalone contract's Go/Kotlin/Swift vectors must remain the shared behavioral reference. GHIF's Go adapter can claim only the cases it actually executes.

The current implementation work is tracked in [Issue #99](https://github.com/mojtaba-arvin/ghif/issues/99), resumable upload work in [Issue #108](https://github.com/mojtaba-arvin/ghif/issues/108), and deletion/pagination/error projections in [Issue #109](https://github.com/mojtaba-arvin/ghif/issues/109). The incomplete legacy branch `feat/issue-108-remote-vault-part-transfer` is not a release or conformance artifact.

## Release and safety boundary

- Keep the optional adapter disabled by default.
- Do not expose it without authenticated subject/tenant binding and the required storage configuration.
- Do not claim draft.4 conformance until the missing completion operation, exact error semantics, shared vectors, and lifecycle integration tests pass.
- Do not change the upstream contract from this repository. Contract changes belong in `remote-vault-contract` and must be adopted here through an explicit pinned-version review.
