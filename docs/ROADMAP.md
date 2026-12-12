# Ghif delivery roadmap

**Status date:** 2026-12-12  
**Current main:** `2f311e87781d1a49d571906313153014c986be68`  
**Release posture:** Remote Vault adapter remains optional. No stable-v1 conformance claim is made.

## Current baseline

The Remote Vault adapter is implemented as an optional boundary around Ghif identity, recording, and deletion services. It remains disabled unless explicitly enabled by deployment configuration. Public contract work is tracked in [remote-vault-contract](https://github.com/mojtaba-arvin/remote-vault-contract); Ghif owns the adapter, persistence, runtime behavior, and operational evidence.

PR [#196](https://github.com/mojtaba-arvin/ghif/pull/196) is merged. It adds:

- A dedicated, domain-separated HMAC-SHA-256 digest for new deletion receipts.
- A separate owner-provided receipt key and non-secret key ID.
- Versioned database metadata for legacy SHA-256 and HMAC-backed receipt digests.
- Compatibility for lookup, replay, and idempotent retry of legacy receipt rows.
- Integration coverage for keyed digest-at-rest, replay, status lookup, and legacy compatibility.

The current receipt-key implementation intentionally supports one active key only. Keep the configured key material and key ID unchanged while HMAC-backed deletion rows exist. Key rotation is not implemented; changing the key makes existing HMAC-backed receipts unresolvable. The implementation fails closed when the key is missing or invalid.

### Verified evidence

| Evidence | Result | Exact source |
|---|---|---|
| Go unit, race, integration, static-analysis and backup/restore checks | Passed | PR policy run [48945889721](https://github.com/mojtaba-arvin/ghif/actions/runs/48945889721), tested head `575b33f65fc24537f8ec57267e7cd14ff784d93e` |
| Compose end-to-end | Passed | PR policy run [48945889721](https://github.com/mojtaba-arvin/ghif/actions/runs/48945889721) |
| Kotlin adapter contract vectors | 49/49 passed | Live conformance run [48945889737](https://github.com/mojtaba-arvin/ghif/actions/runs/48945889737) |
| Swift adapter contract vectors | 49/49 passed | Live conformance run [48945889737](https://github.com/mojtaba-arvin/ghif/actions/runs/48945889737) |
| PostgreSQL test image | Digest-pinned | `postgres@sha256:3267c505060a0052e5aa6e5175a7b41ab6b04da2f8c4540fc6e98a37210aa2d3` |
| Swift test image | Digest-pinned | `swift:6.0.3-jammy@sha256:ae8eacc602559b7060d5aabdfcdf69f79a9fcaac778162ec1be291b71c018331` |

These results establish the tested adapter behavior at the recorded commit. They do not prove provider-side erasure, backup expiry, production RPO/RTO, or stable-v1 conformance.

## Remaining contract gates

| Gate | Ghif issue | Current state | Remaining acceptance |
|---|---|---|---|
| Identity and token lifecycle (contract gate 18) | [#192](https://github.com/mojtaba-arvin/ghif/issues/192) | Open | Complete the IDN-001..014 matrix; verify token type, issuer/audience, scope boundaries, key-set/JWKS behavior, overlap and retirement semantics on the exact contract revision. |
| Durable upload and restart recovery (contract gate 19) | [#194](https://github.com/mojtaba-arvin/ghif/issues/194) | Open | Exercise process termination and restart around every durable upload/finalize/cleanup boundary with PostgreSQL and MinIO; prove idempotent recovery and no orphaned or duplicated state. |
| Cryptographic receipt handling (contract gate 20) | [#193](https://github.com/mojtaba-arvin/ghif/issues/193) | Partially implemented; HMAC slice merged in #196 | Complete CRY-001..016 against the pinned contract; add polling rate limits and invalid-receipt abuse monitoring; define and test a reviewed key-rotation/key-retirement design or retain the explicit single-key limitation as a release blocker. |
| Provider deletion and backup retention (contract gate 21) | [#68](https://github.com/mojtaba-arvin/ghif/issues/68) | Open | Obtain independently verifiable provider-erasure receipts and backup-expiry evidence. Local deletion state is not proof of provider or backup erasure. |

## API and operational work

| Area | Tracking issue | Remaining work |
|---|---|---|
| Deletion status, pagination and error semantics | [#109](https://github.com/mojtaba-arvin/ghif/issues/109) | Complete stable response projections, cursor behavior, request correlation, and uniform error semantics across adapter operations. |
| Operator-controlled provider smoke | [#91](https://github.com/mojtaba-arvin/ghif/issues/91) | Run a credentialed, operator-approved VoxPipe smoke test and retain sanitized evidence; never substitute CI credentials for provider authorization. |
| Mobile API consumer contract | [#174](https://github.com/mojtaba-arvin/ghif/issues/174) | Complete consumer-level coverage for OTP, refresh rotation, device/session behavior, and anti-enumeration guarantees. |
| Privacy-safe telemetry | [#175](https://github.com/mojtaba-arvin/ghif/issues/175) | Complete event and KPI projections without recording receipts, credentials, raw identifiers, or other sensitive payloads. |

## Execution order

1. Complete identity/token lifecycle gate #192.
2. Complete crash/restart durability gate #194.
3. Finish receipt security gate #193, including the full CRY vector suite and abuse controls.
4. Close deletion/status and pagination semantics in #109.
5. Obtain provider and backup evidence for #68, with the operator-controlled smoke in #91.
6. Finish consumer and telemetry work in #174 and #175.

Work may proceed in parallel where dependencies permit, but no gate is considered complete merely because its implementation exists. Every gate requires exact-head tests and retained evidence.

## Release criteria

Do not claim stable v1 or production readiness until:

- Contract gates 18–21 have passed on the pinned contract revision.
- Required adapter vectors pass for each supported implementation.
- PostgreSQL/MinIO restart and recovery evidence is complete.
- Receipt key lifecycle and abuse controls are reviewed and tested.
- Provider erasure and backup expiry have independent evidence.
- The umbrella release criteria in [remote-vault-contract issue #12](https://github.com/mojtaba-arvin/remote-vault-contract/issues/12) are satisfied.

Disposable CI proves only the tested software path. It does not establish production durability, provider erasure, or backup retention.
