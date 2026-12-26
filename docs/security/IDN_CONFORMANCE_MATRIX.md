# Remote Vault IDN-001..014 implementation matrix

This matrix maps the normative identity vectors in Remote Vault Contract
`1.0.0-draft.7` to Ghif's implementation. It is an implementation/test
ledger, not independent acceptance of production identity-provider operation.

**Contract profile revision:** `f5b780e1542ae781812fc6e2b9c456aecd7fc825`  
**Protected main baseline:** `a062fbe9cd2a27cfb3f2a280f3a8545753ad47af`  
**Runtime-code baseline:** `338e923a25a8cacd281a23bb6708964d921cbede`  
**Current implementation branch:** `feat/issue-192-trusted-jwks-cache` (issue #192; exact-head CI pending)

The latest main-branch identity matrix [#51904356811](https://github.com/mojtaba-arvin/ghif/actions/runs/51904356811) passed IDN-001..014 under the local-key-set implementation. That result is historical implementation evidence only: it did not exercise a trusted remote JWKS resolver and therefore cannot close IDN-007, IDN-012 or IDN-013 under the normative profile.

The current-main image baseline is [publish run #51929525039](https://github.com/mojtaba-arvin/ghif/actions/runs/51929525039), source `c760a82edcdefe3d987cf49c8f54d68e1960cfc6`. The JWKS implementation branch is separate from that published image baseline and must pass exact-head CI before it is represented as current production code.

| Vector | Contract expectation | Existing main evidence | JWKS branch coverage | Status |
|---|---|---|---|---|
| IDN-001 | Valid trusted access token with required scope | `TestRemoteVaultIdentityAuthorizationMatrix`; `TestAccessTokenCarriesTypeAndOperationScopes` | Existing tests remain unchanged | PASS on main |
| IDN-002 | Missing or malformed bearer returns 401 | Identity matrix `missing bearer` / `malformed bearer` | Existing tests remain unchanged | PASS on main |
| IDN-003 | Expired token returns 401 | Identity matrix `expired token`; invalid-time token tests | Existing tests remain unchanged | PASS on main |
| IDN-004 | Wrong issuer returns 401 | Identity matrix `wrong issuer` | JWKS resolver is scoped to configured issuer | PASS on main; branch regression pending |
| IDN-005 | Wrong audience returns 401 | Identity matrix `wrong audience` | Existing issuer/audience parser remains enforced | PASS on main; branch regression pending |
| IDN-006 | Invalid signature, `none`, disallowed algorithm/key confusion rejected | Identity matrix invalid-signature/algorithm vectors; strict token parser | Remote keys are restricted to Ed25519 `OKP` signing keys | PASS on main; branch regression pending |
| IDN-007 | Unknown `kid` triggers bounded trusted refresh, then rejects if absent | Main only rejected unknown IDs against a static local set | `TestJWKSResolverUnknownKIDRefreshIsRateLimited`; `TestJWKSResolverRejectsUnknownKIDAfterTrustedRefresh` | PENDING exact-head CI |
| IDN-008 | Revoked token/session returns 401 within freshness bound | Main single-service logout vector | New `TestRemoteVaultIdentityAuthorizationMatrix` creates an independent service/token-manager replica over the same database, measures logout-to-rejection latency and asserts it is at most 1s | PENDING exact-head CI |
| IDN-009 | Missing operation scope returns 403 before mutation | Identity matrix read-only token cannot DELETE; session remains valid | Existing scope enforcement unchanged | PASS on main |
| IDN-010 | Cross-subject resource access returns non-enumerating 404 | Identity matrix attempts cross-subject device deletion | Existing ownership checks unchanged | PASS on main |
| IDN-011 | Client subject/tenant override cannot change verified principal | Identity matrix supplies another subject and verifies authenticated owner remains authoritative | Existing principal derivation unchanged | PASS on main |
| IDN-012 | JWKS outage with no acceptable cached key fails closed | Not exercised by the local-key-set-only main implementation | `TestJWKSResolverFailsClosedOnOutageWithoutCachedKeys`; `TestJWKSResolverUsesKnownStaleKeyOnlyWithinMaximumStaleWindow`; bounded redirect/size tests | PENDING exact-head CI |
| IDN-013 | Old/new keys overlap, then retired key stops validating across replicas | Main only had unit-level local-key-set overlap/retirement | `TestJWKSResolverTwoReplicasObserveRotationRetirementAndEmergencyInvalidation` | PENDING exact-head CI |
| IDN-014 | ID token rejected where API access token is required | Identity matrix `ID token type`; strict `at+jwt` tests | Existing token-type enforcement unchanged | PASS on main; branch regression pending |

## Trusted JWKS implementation requirements

The #192 branch implements the normative contract path rather than waiting for
acceptance of the non-conforming local-key-set-only production profile:

1. One out-of-band HTTPS JWKS URL per configured issuer. No token-supplied
   `jku`, `jwk`, issuer or algorithm selection.
2. TLS 1.2+, redirect rejection, bounded fetch timeout and response size,
   strict Ed25519 JWK validation, duplicate-member/key-ID rejection and
   issuer-scoped cache.
3. Two-minute default fresh cache, ten-minute maximum stale grace and
   five-second rate limit for unknown-key/refresh attempts.
4. Known cached keys may be used during an outage only within maximum stale
   grace. No acceptable cached key means fail closed and not ready.
5. Emergency invalidation by removing the compromised key from the issuer JWKS
   and sending `SIGHUP` to every API replica; readiness requires a fresh key
   set after invalidation.
6. Exact-head tests for unknown-kid refresh, outage, ETag/304, response limits,
   multi-replica overlap/retirement and emergency invalidation.

## Remaining operational boundary

Passing the JWKS code tests will establish implementation behavior, not
production identity-provider acceptance. Production issuer/audience rollout,
secret-manager key custody, real tenant-membership source and measured
all-replica deployment convergence remain deployment evidence. The GHif-owned
implementation must not be deferred for a contract-owner decision: the
normative contract requires trusted JWKS. Keep #192 open until the exact-head
Go/race/identity workflow passes and the measured cross-replica revocation
bound is recorded. Keep the broader GHif #99 and Remote Vault contract gates
open until their independent production evidence is complete.
