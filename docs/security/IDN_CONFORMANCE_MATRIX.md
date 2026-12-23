# Remote Vault IDN-001..014 implementation matrix

This matrix maps the normative identity vectors in Remote Vault Contract
`1.0.0-draft.7` to Ghif's current configured local-key-set implementation.
It is an implementation/test ledger, not independent acceptance of the
deployment trust model or production identity-provider evidence.

**Contract profile revision:** `f5b780e1542ae781812fc6e2b9c456aecd7fc825`
**Ghif runtime baseline:** `e51dcce7bc2ecca837ee46630c2369e952e59877` (merged PR #435; its tested PR head `d077c9dc3607a384d5e5a640d0a011fec0b8ce97` has the identical Git tree `467525919b35930d98a2e81eebdee7ce9c65e6a9`).
**Execution:** the dedicated `identity-conformance.yml` workflow runs the
PostgreSQL-backed HTTP matrix and token-manager unit tests with the race
detector. The existing live Kotlin/Swift adapter workflow is also triggered
for this matrix/workflow change; adapter results are regression evidence and
are not counted as IDN vector IDs unless the run explicitly emits that ID.

**Latest exact-main run:** Gateway GH-001 dispatched [#51307611960](https://github.com/mojtaba-arvin/ghif/actions/runs/51307611960) against exact main SHA `d3b3015ee10a0e69b6e9a1b46a75d39d7289c9f9`; the dedicated `IDN-001..014 Go integration vectors` job passed using PostgreSQL `postgres@sha256:3267c505060a0052e5aa6e5175a7b41ab6b04da2f8c4540fc6e98a37210aa2d3` and the immutable Remote Vault Contract profile revision `f5b780e1542ae781812fc6e2b9c456aecd7fc825`. Current GHif `main` at this audit is `1580db70a738ab0e6575dee99f4974f40a99bc48`; the only change after the tested SHA was documentation-only PR #470, with no identity runtime changes. The earlier exact-head run [#50661559050](https://github.com/mojtaba-arvin/ghif/actions/runs/50661559050) remains historical evidence for the same merged runtime baseline `e51dcce7bc2ecca837ee46630c2369e952e59877`. These are implementation/test results, not independent trust-model or production identity-provider acceptance.

| Vector | Contract expectation | Ghif implementation/test mapping | Status | Remaining boundary |
|---|---|---|---|---|
| IDN-001 | Valid trusted access token with required scope | `TestRemoteVaultIdentityAuthorizationMatrix` valid-token request; `TestAccessTokenCarriesTypeAndOperationScopes` | PASS | Disposable local-key-set mode only; production issuer acceptance remains open. |
| IDN-002 | Missing or malformed bearer returns 401 | Identity matrix subtests `missing bearer`, `malformed bearer` | PASS | No production identity-provider acceptance. |
| IDN-003 | Expired token returns 401 | Identity matrix subtest `expired token`; `TestTokenManagerRejectsWrongIssuerAndInvalidTimeClaims` | PASS | Deployment clock-skew and freshness measurements remain open. |
| IDN-004 | Wrong issuer returns 401 | Identity matrix subtest `wrong issuer`; token-manager negative-claim tests | PASS | Issuer configuration is deployment-owned. |
| IDN-005 | Wrong audience returns 401 | Identity matrix subtest `wrong audience`; `TestAccessTokenValidation` | PASS | Production audience configuration remains unverified. |
| IDN-006 | Invalid signature, `none`, disallowed algorithm/key confusion rejected | Identity matrix subtests `invalid signature`, `disallowed symmetric algorithm`, `none algorithm`; strict Ed25519 parser tests | PASS | No external issuer key trust is implied. |
| IDN-007 | Unknown `kid` rejected after bounded trusted-key resolution | Identity matrix subtest `unknown key id`; `TestTokenManagerRejectsIDTokensUnknownKeysAndDuplicateJSON` | PARTIAL | Local key-set mode fails closed; remote JWKS refresh/cache is not implemented. |
| IDN-008 | Revoked token/session returns 401 within freshness bound | Identity matrix logs out the first synthetic session and verifies the same token is rejected | PASS | Production revocation propagation time is not measured. |
| IDN-009 | Missing operation scope returns 403 before mutation | Identity matrix read-only token cannot DELETE; subsequent session read remains valid | PASS | Deployment scope rollout/authorization audit remains open. |
| IDN-010 | Cross-subject resource access returns non-enumerating 404 | Identity matrix attempts to delete the second subject's device using the first subject's token | PASS | Disposable resource boundary only. |
| IDN-011 | Client subject/tenant override cannot change verified principal | Identity matrix supplies another subject in query/header and verifies created device remains owned by authenticated subject | PASS | Production tenant-membership source remains deployment-owned. |
| IDN-012 | JWKS outage with no acceptable cached key fails closed | Not applicable to the current out-of-band local-key-set trust model | N/A — pending independent acceptance | No remote JWKS fetch/cache/outage implementation. Contract #18 must independently accept the local-key-set profile or require trusted JWKS support. |
| IDN-013 | Old/new keys overlap, then retired key stops validating | `TestTokenManagerKeyRotationOverlapAndJWKS` verifies old/new overlap, public-only JWKS and rejection after retirement | PARTIAL | Operator rollout across replicas, cache freshness, retirement deadline and emergency invalidation are not measured. |
| IDN-014 | ID token rejected where API access token is required | Identity matrix subtest `ID token type`; token-manager strict `at+jwt` tests | PASS | Production issuer token profile remains subject to independent acceptance. |

## Explicit acceptance gaps

1. The dedicated workflow must pass on the exact PR head and record the
   PostgreSQL image digest, Ghif SHA and contract SHA.
2. The local-key-set trust model is out-of-band and must be independently
   accepted by Remote Vault Contract gate #18. Do not silently equate it with
   remote JWKS discovery, cache refresh or outage behavior.
3. IDN-007 remains partial because unknown-key rejection is covered but remote
   JWKS refresh is not implemented.
4. IDN-012 remains N/A until the local-key-set profile is accepted or a trusted
   JWKS client is implemented.
5. IDN-013 has unit-level overlap/retirement coverage but still requires
   measured deployment rollout, cache freshness, revocation and emergency
   invalidation bounds.
6. No production issuer, real user, production credential or external paid
   identity service is used by this workflow.

Passing this matrix advances implementation evidence only. Keep Ghif #192,
Remote Vault Contract #18 and umbrella #12 open until the independent trust
decision and operational evidence are complete.
