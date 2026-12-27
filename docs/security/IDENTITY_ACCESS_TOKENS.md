# First-party access-token trust and key lifecycle

**Status:** trusted issuer-scoped JWKS verification is implemented and merged by PR #533 (runtime merge `ca3bac746fd28566b8c4ec94a9407994fe6f8423`; exact tested PR head `8d8de3183a07ed2e02e05fcbdaa2e76819d9ce3a`). Exact-head IDN-001..014, Go/race/policy, CRY and Kotlin/Swift adapter checks passed in runs #51936395784, #51936395739, #51936395724 and #51936395730. Production issuer/key custody, replica rollout, measured cache freshness/revocation, tenant-membership configuration and emergency invalidation remain deployment acceptance under #534. Local/test runtime may continue to use an explicitly configured local key set.

## Trust boundary

- Ghif issues Ed25519 access tokens with `alg=EdDSA`, `typ=at+jwt`, a configured `kid`, issuer, audience, subject, session ID, JTI, issued-at, not-before, expiry and canonical operation scopes.
- Production verification resolves `kid` only from the out-of-band configured JWKS URL for `GHIF_AUTH_ISSUER`. A token header or claim cannot select an issuer, URL, key, algorithm or redirect target.
- The configured JWKS endpoint must use HTTPS. The resolver enforces TLS 1.2+, rejects redirects, userinfo, query strings and fragments, and accepts only bounded JSON/JWK-set responses.
- Only Ed25519 signing keys are accepted: `kty=OKP`, `crv=Ed25519`, `use=sig`, `alg=EdDSA`, unique valid `kid`, and exactly 32 public-key bytes in `x`. Private JWK material, duplicate members/IDs, unsupported fields and malformed keys are rejected.
- The existing `/.well-known/jwks.json` handler publishes the service's configured public verification set. It never publishes private key material. The configured remote JWKS URL must identify the trusted key set for the configured issuer and contain the public key corresponding to every token signer accepted by the service. It must be independently reachable by every API replica; do not point it at a readiness-gated load balancer that routes only to those same unready replicas. Use an independently served issuer endpoint or static JWKS distribution to avoid a bootstrap cycle.
- The local public-key set remains necessary for publishing the service's JWKS and for explicit local/test mode. In production, signature verification uses the trusted remote resolver.
- The verifier validates issuer, audience, expiry, issued-at, token age, required claims and the supported canonical scope vocabulary. It never accepts token-supplied `jku` or `jwk` material.

## Bounded JWKS cache and outage behavior

Defaults are intentionally bounded and can be overridden only through deployment configuration:

| Setting | Environment variable | Default |
|---|---|---:|
| Trusted issuer endpoint | `GHIF_AUTH_JWKS_URL` | Required in production |
| Fresh cache lifetime | `GHIF_AUTH_JWKS_CACHE_TTL` | 2m |
| Maximum stale-key grace | `GHIF_AUTH_JWKS_MAX_STALE` | 10m |
| Fetch timeout | `GHIF_AUTH_JWKS_FETCH_TIMEOUT` | 3s |
| Unknown-key/refresh cooldown | `GHIF_AUTH_JWKS_REFRESH_COOLDOWN` | 5s |
| Maximum response body | `GHIF_AUTH_JWKS_MAX_RESPONSE_BYTES` | 65536 |

- Cache entries are scoped to the configured issuer and key ID; resolver instances do not share keys across issuers.
- A known key is used directly only while its cache is fresh. Once expired, the resolver attempts a bounded refresh.
- If refresh fails, a previously known key may be used only until the configured maximum stale deadline. After that deadline, verification fails closed.
- An unknown `kid` triggers a rate-limited refresh from the configured trusted URL. If the key is still absent, the token is rejected. Unknown IDs never cause arbitrary URL fetches.
- A JWKS outage with no acceptable cached key fails closed. A 304 response may extend the bounded freshness window only when a previously cached representation exists.
- The API readiness check requires a fresh or still-acceptable trusted key set and verifies that the active signer public key exactly matches the key published by the configured issuer. An empty cache, mismatched signer key or JWKS outage without an acceptable cached key is not ready.
- To invalidate trust during a compromise response, first remove the compromised key from the issuer's JWKS set, then send `SIGHUP` to every Ghif API replica. The signal clears each in-memory JWKS cache. Each replica remains unready and rejects authenticated requests until it obtains the new trusted key set. Record convergence and rejection evidence; do not claim invalidation after signalling only one replica.

## Configuration

Set these values only in the operator's secret/configuration system:

- `GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY`: standard-base64 encoding of an Ed25519 32-byte seed or a consistent 64-byte private key. The service derives/validates the private key and retains only the active signer in memory.
- `GHIF_AUTH_ACCESS_TOKEN_KEY_ID`: active signing key ID (1–32 ASCII letters, digits, dot, underscore or hyphen).
- `GHIF_AUTH_ACCESS_TOKEN_VERIFY_KEYS`: optional semicolon-separated `key-id:base64-public-key` entries. Each public key is standard-base64 encoding of exactly 32 Ed25519 public-key bytes. The active key ID and its matching public key are mandatory when this set is supplied. At most four distinct IDs are accepted.
- `GHIF_AUTH_ISSUER` and `GHIF_AUTH_AUDIENCE`: required non-empty trust identifiers.
- `GHIF_AUTH_JWKS_URL`: required in `GHIF_RUNTIME_MODE=production`; an absolute HTTPS URL for the configured issuer's trusted JWKS document, without userinfo, query or fragment.

The production Compose override sets `GHIF_RUNTIME_MODE=production`, requires auth to be enabled and refuses to start without `GHIF_AUTH_JWKS_URL`. The base/local Compose profile defaults to local mode and may omit the remote URL. Never put private key material in source control, issues, pull-request descriptions, workflow artifacts, logs or public JWKS output. Do not reuse the OTP pepper, refresh-token pepper, cursor key, receipt key, tombstone signing key or provider credentials.

Generate keys with a cryptographically secure Ed25519 implementation inside the approved secret-management boundary. The issuer JWKS endpoint and the service's signing configuration must be rolled out as one coordinated trust change.

## Planned rotation procedure

1. Generate a new Ed25519 key pair in the operator's approved secret-management boundary and assign a new, never-reused key ID.
2. Publish the new public key in the trusted issuer JWKS while retaining the previous public key. Configure the new private key as the sole active signer and update the local public-key publication set so the service's published JWKS includes both public keys.
3. Roll out the new signer/configuration to every Ghif replica. Verify that every replica can fetch the same issuer JWKS and that newly issued tokens use the new `kid`.
4. Allow the 2-minute default cache lifetime (or the configured value) for normal replica convergence. Confirm both old and new keys work during the overlap window.
5. Retire the old key by removing it from the issuer JWKS. With a reachable JWKS endpoint, replicas stop accepting the old key after their next bounded refresh. If the endpoint is unavailable, the old key can remain usable only until the configured 10-minute maximum stale deadline.
6. Verify the retired `kid` is rejected on every replica and the current `kid` remains accepted. Record the issuer revision, cache/refresh timestamps and exact test evidence.
7. For suspected compromise, remove the key from the trusted issuer JWKS and the service's local public-key publication set, revoke affected sessions, and send `SIGHUP` to all replicas immediately; do not wait for the normal cache TTL. Confirm readiness and token rejection on every replica.

Access tokens currently have a 15-minute maximum lifetime. The overlap and retirement plan must account for token lifetime, clock leeway, cache freshness and deployment propagation. The application does not automatically schedule retirement; the operator owns the key lifecycle and must verify actual replica convergence.

## Access-token scope boundary

- `vault:read` authorizes the read projections of the opt-in Remote Vault API.
- `vault:write` authorizes its mutation projections, including account and recording deletion requests.
- Scope checks occur in middleware before the protected handler performs resource lookup or mutation. Insufficient scope returns `403 FORBIDDEN`.
- Cross-subject resource access remains subject to owner/device authorization and non-enumerating `404` behavior; a scope does not grant cross-tenant access.
- The existing first-party OTP/refresh flow issues the current default read/write scope set. Narrower tokens can be issued explicitly through the scoped issuance API; clients must not infer that every token is read-only.
- This document does not add scopes for unrelated first-party routes or change the separate VoxPipe OIDC scopes.

## Verification and acceptance boundary

The merged PR #533 implementation includes tests for trusted HTTPS JWKS parsing, unknown-key refresh/rate limiting, bounded stale-key use, outage fail-closed behavior, redirect/size limits, ETag refresh, two-replica overlap/retirement and emergency cache invalidation. Exact-head IDN-001..014 passed in run #51936395739. Production issuer/key custody, real user/tenant membership, rollout timing and external identity-provider operation remain deployment evidence; local CI tests do not substitute for those facts.

Do not claim stable Remote Vault v1 identity conformance until the trusted issuer configuration is deployed, all-replica rotation/revocation evidence is recorded, and the corresponding contract gate is independently accepted (#534 / Remote Vault #18).
