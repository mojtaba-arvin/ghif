# Remote Vault IDN-001..014 implementation matrix

This matrix maps the normative identity vectors in Remote Vault Contract
`1.0.0-draft.7` to Ghif's implementation. It is an implementation/test
ledger, not independent acceptance of production identity-provider operation.

**Contract profile revision:** `f5b780e1542ae781812fc6e2b9c456aecd7fc825`
**Runtime implementation merge:** protected-main commit `ca3bac746fd28566b8c4ec94a9407994fe6f8423` (PR #533).
**Exact tested PR head:** `8d8de3183a07ed2e02e05fcbdaa2e76819d9ce3a`.
**Implementation status:** trusted issuer-scoped JWKS resolver merged; no active implementation branch remains.

The exact-head IDN-001..014 workflow [#51936395739](https://github.com/mojtaba-arvin/ghif/actions/runs/51936395739) passed all 14 vectors against the merged trusted-JWKS implementation. The previous local-key-set-only run [#51904356811](https://github.com/mojtaba-arvin/ghif/actions/runs/51904356811) is historical and is not the acceptance evidence for IDN-007, IDN-012 or IDN-013.

The PR #533 exact-head policy run [#51936395784](https://github.com/mojtaba-arvin/ghif/actions/runs/51936395784) also passed. Production issuer/key custody and rollout remain separate acceptance under #534.

| Vector | Contract expectation | Existing implementation evidence | Merged PR #533 trusted-JWKS coverage | Exact-head status |
|---|---|---|---|---|
| IDN-001 | Valid trusted access token with required scope | `TestRemoteVaultIdentityAuthorizationMatrix`; `TestAccessTokenCarriesTypeAndOperationScopes` | Existing tests remain unchanged | PASS — PR #533 exact-head run #51936395739 |
| IDN-002 | Missing or malformed bearer returns 401 | Identity matrix `missing bearer` / `malformed bearer` | Existing tests remain unchanged | PASS — PR #533 exact-head run #51936395739 |
| IDN-003 | Expired token returns 401 | Identity matrix `expired token`; invalid-time token tests | Existing tests remain unchanged | PASS — PR #533 exact-head run #51936395739 |
| IDN-004 | Wrong issuer returns 401 | Identity matrix `wrong issuer` | JWKS resolver is scoped to configured issuer | PASS — PR #533 exact-head run #51936395739 |
| IDN-005 | Wrong audience returns 401 | Identity matrix `wrong audience` | Existing issuer/audience parser remains enforced | PASS — PR #533 exact-head run #51936395739 |
| IDN-006 | Invalid signature, `none`, disallowed algorithm/key confusion rejected | Identity matrix invalid-signature/algorithm vectors; strict token parser | Remote keys are restricted to Ed25519 `OKP` signing keys | PASS — PR #533 exact-head run #51936395739 |
| IDN-007 | Unknown `kid` triggers bounded trusted refresh, then rejects if absent | Main only rejected unknown IDs against a static local set | `TestJWKSResolverUnknownKIDRefreshIsRateLimited`; `TestJWKSResolverRejectsUnknownKIDAfterTrustedRefresh` | PASS — PR #533 exact-head run #51936395739 |
| IDN-008 | Revoked token/session returns 401 within freshness bound | Main single-service logout vector | New `TestRemoteVaultIdentityAuthorizationMatrix` creates an independent service/token-manager replica over the same database, measures logout-to-rejection latency and asserts it is at most 1s | PASS — PR #533 exact-head run #51936395739 |
| IDN-009 | Missing operation scope returns 403 before mutation | Identity matrix read-only token cannot DELETE; session remains valid | Existing scope enforcement unchanged | PASS — PR #533 exact-head run #51936395739 |
| IDN-010 | Cross-subject resource access returns non-enumerating 404 | Identity matrix attempts cross-subject device deletion | Existing ownership checks unchanged | PASS — PR #533 exact-head run #51936395739 |
| IDN-011 | Client subject/tenant override cannot change verified principal | Identity matrix supplies another subject and verifies authenticated owner remains authoritative | Existing principal derivation unchanged | PASS — PR #533 exact-head run #51936395739 |
| IDN-012 | JWKS outage with no acceptable cached key fails closed | Not exercised by the local-key-set-only main implementation | `TestJWKSResolverFailsClosedOnOutageWithoutCachedKeys`; `TestJWKSResolverUsesKnownStaleKeyOnlyWithinMaximumStaleWindow`; bounded redirect/size tests | PASS — PR #533 exact-head run #51936395739 |
| IDN-013 | Old/new keys overlap, then retired key stops validating across replicas | Main only had unit-level local-key-set overlap/retirement | `TestJWKSResolverTwoReplicasObserveRotationRetirementAndEmergencyInvalidation` | PASS — PR #533 exact-head run #51936395739 |
| IDN-014 | ID token rejected where API access token is required | Identity matrix `ID token type`; strict `at+jwt` tests | Existing token-type enforcement unchanged | PASS — PR #533 exact-head run #51936395739 |

## Trusted JWKS implementation requirements

Merged PR #533 implements the normative contract path rather than waiting for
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

Passing the merged JWKS tests establishes implementation behavior, not
production identity-provider acceptance. Production issuer/audience rollout,
secret-manager key custody, real tenant-membership source and measured
all-replica deployment convergence remain deployment evidence under #534.
The GHif-owned implementation is complete; keep #534 and the broader GHif #99
and Remote Vault contract gates open until their independent production
evidence and contract acceptance are complete.
