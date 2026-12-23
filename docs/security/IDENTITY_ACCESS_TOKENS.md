# First-party access-token trust and key lifecycle

**Status:** Ghif's first-party issuer uses an operator-provisioned local verification-key set. This is an out-of-band trust profile, not a remote-JWKS discovery or refresh client. It is an implementation profile for review against Remote Vault security gate 18; it is not, by itself, evidence that the upstream contract has accepted the profile.

## Trust boundary

- Ghif issues Ed25519 access tokens with `alg=EdDSA`, `typ=at+jwt`, a configured `kid`, issuer, audience, subject, session ID, JTI, issued-at, not-before, expiry and canonical operation scopes.
- The verifier accepts only EdDSA and only key IDs present in the process's configured public-key set. It validates issuer, audience, expiry, issued-at, token age, required claims and the supported canonical scope vocabulary.
- The public `/.well-known/jwks.json` endpoint publishes the same configured public verification set. It never publishes private key material.
- The key set is supplied out-of-band by the operator through immutable deployment configuration. Ghif does not fetch arbitrary `jku` URLs, follow token-supplied key locations, or dynamically refresh trust from a remote JWKS endpoint.
- Consumers must configure the expected issuer and audience and obtain the issuer's JWKS endpoint through their trusted deployment configuration and authenticated transport. A JWKS response is not a trust anchor merely because a token points to it.
- A missing or inconsistent active signing key, key ID, verification set, issuer or audience causes auth-enabled startup to fail. There is no fallback to an unverified key or remote URL.

The local key-set model deliberately separates signing authority from verification authority: the running service holds one active private signing key and zero to three additional public-only overlap keys (four verification keys maximum).

## Configuration

Set these values only in the operator's secret/configuration system:

- `GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY`: standard-base64 encoding of an Ed25519 32-byte seed or a consistent 64-byte private key. The service derives/validates the private key and retains only the active signer in memory.
- `GHIF_AUTH_ACCESS_TOKEN_KEY_ID`: active signing key ID (1–32 ASCII letters, digits, dot, underscore or hyphen).
- `GHIF_AUTH_ACCESS_TOKEN_VERIFY_KEYS`: optional semicolon-separated `key-id:base64-public-key` entries. Each public key is standard-base64 encoding of exactly 32 Ed25519 public-key bytes. The active key ID and its matching public key are mandatory when this set is supplied. At most four distinct IDs are accepted.
- `GHIF_AUTH_ISSUER` and `GHIF_AUTH_AUDIENCE`: required non-empty trust identifiers.

If `GHIF_AUTH_ACCESS_TOKEN_VERIFY_KEYS` is omitted, only the active key is trusted. That is a valid single-key configuration, but it does not provide an overlap window for rotation.

Generate keys with a cryptographically secure Ed25519 implementation outside the repository. Never put private key material in source control, issues, pull-request descriptions, workflow artifacts, logs or public JWKS output. Do not reuse the OTP pepper, refresh-token pepper, cursor key, receipt key, tombstone signing key or provider credentials.

## Planned rotation procedure

Treat each configuration rollout as an atomic trust-set change and ensure all replicas converge on the same configuration.

1. Generate a new Ed25519 key pair in the operator's approved secret-management boundary. Assign a new, never-reused key ID.
2. Prepare the deployment configuration with the new private key as the sole active signer. Set `GHIF_AUTH_ACCESS_TOKEN_KEY_ID` to the new ID. Set `GHIF_AUTH_ACCESS_TOKEN_VERIFY_KEYS` to include both the new public key and every still-valid previous public key.
3. Validate that the active ID maps to the public key derived from the active private key. Roll out the configuration to all Ghif replicas. A replica that cannot load the complete matching key set must not serve authenticated traffic.
4. Verify the JWKS endpoint from the deployed service. Confirm the new and overlap public keys are present, IDs are unique, and no private fields are published. Verify newly issued tokens use the new `kid`.
5. Keep previous public keys during the overlap period so already-issued access tokens continue to validate. Access tokens currently have a 15-minute maximum lifetime; account for this lifetime, the configured clock leeway, rollout propagation and consumer JWKS cache behavior before retiring an old key.
6. Retire a previous key by removing its public entry from the verification set and rolling out the new immutable configuration to every replica. Verify the old `kid` is rejected and the new `kid` remains accepted.
7. Record the non-secret key IDs, rollout/config revision, overlap start/end and verification evidence in the operator's controlled change record. Never record private key bytes or derived secret material.

The application does not automatically schedule retirement or calculate a calendar retirement time. The operator owns the overlap window and must verify actual token lifetime, deployment convergence and consumer cache behavior before removing a key.

## Emergency invalidation

If a signing key is suspected compromised, remove its public key from the verification set and roll out the replacement configuration to every replica as an emergency trust-set change. Verify the compromised `kid` is rejected by every serving instance. Issue with a new key ID and assess/revoke affected sessions through the normal session-revocation mechanism. Do not preserve a compromised public key merely to maintain availability, and do not claim invalidation until all replicas have converged.

Because trust is process configuration rather than a remote JWKS refresh, revocation latency is bounded by the operator's configuration rollout and traffic convergence, not by a built-in polling interval. The service has no remote key-set outage mode; an unavailable or invalid local configuration fails startup rather than silently trusting stale external data.

## Access-token scope boundary

- `vault:read` authorizes the read projections of the opt-in Remote Vault API.
- `vault:write` authorizes its mutation projections, including account and recording deletion requests.
- Scope checks occur in middleware before the protected handler performs resource lookup or mutation. Insufficient scope returns `403 FORBIDDEN`.
- Cross-subject resource access remains subject to the existing owner/device authorization and non-enumerating `404` behavior; a scope does not grant cross-tenant access.
- The existing first-party OTP/refresh flow issues the current default read/write scope set. Narrower tokens can be issued explicitly through the scoped issuance API; clients must not infer that every token is read-only.
- This document does not add scopes for unrelated first-party routes or change the separate VoxPipe OIDC scopes.

## Verification and acceptance boundary

Unit/config tests cover strict token typing and parsing, key-set validation, active/previous overlap, public-only JWKS publication, retired-key rejection, and scope denial before handler execution. The disposable live Kotlin/Swift adapter workflow exercises identities signed by both active and previous keys.

These checks do not prove an external JWKS refresh protocol, production key custody, operator rollout timing, compromise response timing, or independent acceptance of this local-key-set profile. Keep Ghif issue #192 and Remote Vault contract gate #18 open until the complete IDN-001..014 matrix, exact-head live evidence, operational key-lifecycle review and upstream profile acceptance are recorded. Do not claim stable Remote Vault v1 conformance from this implementation slice.


## Current-main evidence overlay — 2026-12-23

Ghif protected `main` at this audit is `1580db70a738ab0e6575dee99f4974f40a99bc48`. The latest exact-main IDN-001..014 Go integration workflow [#51307611960](https://github.com/mojtaba-arvin/ghif/actions/runs/51307611960) passed on source SHA `d3b3015ee10a0e69b6e9a1b46a75d39d7289c9f9` using the pinned PostgreSQL image and Remote Vault Contract profile. The only change after that tested SHA was documentation-only PR #470; the identity runtime tree is unchanged.

The latest live Kotlin/Swift adapter baseline remains green in [run #51301065119](https://github.com/mojtaba-arvin/ghif/actions/runs/51301065119). Later PR #462 changed CRY reporting/tests, while PRs #467, #469 and #470 changed documentation/CI only; none changed the identity runtime implementation.

IDN-007 remains PARTIAL because remote JWKS refresh/cache is not implemented. IDN-012 remains N/A pending independent acceptance of the out-of-band local-key-set profile or a decision to implement trusted JWKS. IDN-013 still requires measured multi-replica rollout, cache freshness, revocation propagation, key retirement and emergency invalidation bounds. The local-key-set trust profile remains subject to independent Remote Vault Contract gate #18 acceptance; no production issuer or stable-v1 identity acceptance is implied.
