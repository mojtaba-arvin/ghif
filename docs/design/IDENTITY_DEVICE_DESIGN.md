# Identity and device domain design (Issue #17)

**Status:** implementation is in progress on `feat/issue-17-identity-device`, based on merged #15 main. This document records the current implementation decisions; final acceptance still depends on exact-head CI and review.

## Persistence conventions inherited from #15

- PostgreSQL is the source of truth; use the existing bounded `pgxpool.Pool`.
- Migrations are embedded SQL files named `NNNNNN_description.up.sql` and matching `.down.sql`, applied one version per transaction and recorded in `schema_migrations`; the runner serializes concurrent migration processes with a PostgreSQL advisory transaction lock.
- Merged #15 owns migrations 000001 (`storage_objects`) and 000002 (storage-object creation index). Identity starts at 000003 and adds users, OTP challenges, rate-limit buckets, devices, sessions and supporting indexes through 000011. No #15 migration files are modified.
- Keep repositories and domain services inside the Go modular monolith. HTTP handlers must not contain SQL or OTP/token cryptography.
- No identity behavior, OTP provider, account state or product-specific rule belongs in VoxPipe or the mobile applications.

## Domain model proposal

### User
- UUID primary key.
- Canonical `phone_e164` as the unique identity key; normalize at the boundary with a maintained phone-number library and explicit region handling for national-format input.
- Created/updated timestamps and a minimal account status.
- Treat phone number as personal data: never include it in routine logs, metrics labels, or generic auth responses.

### OTP challenge
- UUID challenge ID; canonical phone identity reference; purpose; creation/expiry timestamps; attempt count and maximum; resend-after timestamp; consumed/locked state.
- Generate codes using `crypto/rand`. Store only a keyed verifier (HMAC-SHA-256 with a server-side pepper plus a per-challenge random nonce), never the plaintext code or a reversible encoding.
- Compare verifiers in constant time. Pepper is injected from deployment secrets and is never stored in PostgreSQL, source control, fixtures or CI.
- Expiry, attempt count, resend cooldown and consumption must be enforced atomically in PostgreSQL transactions. Replays and over-attempted challenges fail closed.
- The API response must not reveal whether a phone number already belongs to an account.

### Session and refresh-token family
- Access token: short-lived signed JWT with issuer, audience, subject, issued-at, expiry, token ID and key ID. Validate algorithm allowlist, signature, issuer, audience, expiry and not-before. Key rotation must retain only explicitly configured verification keys.
- Refresh token: opaque cryptographically random value (at least 256 bits); persist only a keyed hash/verifier, never the raw token.
- Rotation is one-time and transactional. A successful refresh consumes the old token and creates a replacement in the same family. Reuse of a consumed token revokes the family and its active descendants according to the documented policy.
- Revocation and expiry must be checked server-side; logout and device revocation revoke associated sessions.

### Device
- UUID primary key, owning user ID, client-generated stable device identifier, optional display name/platform, created/last-seen timestamps and nullable revoked timestamp.
- Unique constraint on (user_id, client_device_id). Never trust a client-supplied user ID.
- Every list/detail/revoke operation scopes by the authenticated subject. Device revocation is idempotent and revokes sessions bound to that device.

### Rate-limit state
- Persist atomic counters/window state for challenge requests and verification attempts. Apply independent limits by normalized-phone keyed digest, source-network keyed digest, and device identifier where available.
- Hash or otherwise minimize network/device identifiers used for abuse controls; define retention and avoid raw-IP logging.
- Return generic throttling errors with bounded retry hints; do not expose account existence or internal counter state.

## Proposed HTTP surface (not yet a published public contract)

- `POST /v1/auth/otp/challenges`: request a challenge; generic response regardless of account existence.
- `POST /v1/auth/otp/verify`: challenge ID + code; return access token and one-time refresh token only on success.
- `POST /v1/auth/refresh`: rotate a refresh token; detect replay and revoke its family.
- `POST /v1/auth/logout`: revoke current session/family according to explicit logout semantics.
- `POST /v1/devices`: register or idempotently update the current user's device.
- `GET /v1/devices`: list only the current user's devices.
- `DELETE /v1/devices/{deviceID}`: revoke only a device owned by the current user.

Do not expose database models directly. Use stable error codes and avoid returning whether a phone number maps to an existing account. This is an internal proposal for #17, not the Remote Vault v1 contract and not a promise of compatibility with #2.

## Provider boundary

- Define an `OTPDelivery` interface that accepts a destination and message payload, with no provider credentials in domain code.
- A deterministic fake provider captures test deliveries in memory and exists only in `_test.go`; it is the only provider used by ordinary CI.
- A real Kavenegar adapter is optional and must remain disabled unless the owner supplies credentials through deployment secret configuration. Never run real SMS delivery in CI.
- Delivery failures must not mark a challenge as delivered or verified; define retry semantics without revealing codes in logs.

## Transaction and concurrency rules

1. Challenge issuance creates/updates rate-limit state and challenge atomically before dispatching delivery. Delivery failure marks the challenge unusable or retryable under a documented bounded policy.
2. Verification locks the challenge row, checks expiry/attempts/verifier, increments failures atomically, and consumes successful challenges exactly once.
3. Refresh locks the token/session family state; old-token consumption and replacement creation commit together.
4. Reuse detection revokes the family in the same transaction that detects replay.
5. Device revocation and bound-session revocation commit together.
6. Unique constraints and conditional updates are the final concurrency guard; application-level read-then-write checks alone are insufficient.

## Security test matrix

| Area | Positive case | Negative / adversarial cases |
|---|---|---|
| Phone normalization | Equivalent national/international inputs normalize to one E.164 identity | Invalid number, ambiguous region, extension, malformed Unicode/digits |
| OTP generation/storage | Secure random code; verifier can be checked | No plaintext persistence/logging; pepper absent/rotated; verifier mismatch |
| OTP expiry | Valid challenge before expiry | Expired challenge, clock boundary, replay after consumption |
| OTP attempts | Correct code succeeds once | Wrong code increments atomically; max-attempt lockout; concurrent brute-force requests |
| OTP resend | Cooldown expires then resend allowed | Immediate resend, parallel resend race, per-phone/IP/device rate exhaustion |
| Enumeration | Same generic response for known/unknown phone | Timing/body/status differences disclose account existence |
| Delivery | Fake provider receives deterministic test message | Provider timeout, rejection, duplicate delivery, secret missing; no code in logs |
| Access JWT | Valid issuer/audience/key accepted | Wrong algorithm, invalid signature, unknown key ID, wrong issuer/audience, expired/not-yet-valid token |
| Refresh rotation | One refresh creates exactly one replacement | Reuse old token, parallel refresh, revoked/expired token, cross-family substitution |
| Device ownership | User lists/registers/revokes own device | User A reads/revokes User B device; guessed IDs; revoked device session remains usable |
| Session revocation | Logout and device revoke invalidate session | Replay after revocation, stale access-token policy mismatch |
| Persistence | Migration up/down and restart preserve expected state | Partial migration, concurrent migration, rollback with dependent data |
| Privacy | Generic errors and redacted logs | OTP, raw refresh token, signing key, full phone, raw IP in logs/errors/metrics |
| Rate limiting | Independent limits reset as specified | Counter race, spoofed client device ID, distributed retry bypass |

All security tests must use fake delivery and test-only keys. Assert log output and HTTP responses do not contain the OTP, raw refresh token, pepper, signing key, or full phone number.

## Implementation order after #15

1. Re-fetch main and the merged #15 migration/pool APIs; compare them with this design.
2. Add identity migrations only after that audit, using the final next migration version.
3. Implement phone normalization and repository constraints.
4. Implement OTP challenge service, fake delivery and atomic rate limiting.
5. Implement access-token validation and refresh rotation/reuse detection.
6. Implement device registry and session ownership enforcement.
7. Add handler integration tests, race tests, migration-upgrade tests and redaction assertions.
8. Add Kavenegar only if owner credentials and a separate explicit enablement path are supplied.

## Explicit non-goals

No recording upload, audio object lifecycle, processing jobs, VoxPipe adapter, mobile implementation, published Remote Vault contract, account billing, or license change is part of #17.


## Current implementation decisions (Issue #17)

- Phone numbers are normalized to E.164 using `github.com/nyaruka/phonenumbers/v2 v2.0.10`; national input requires a region, international input is parsed independently, invalid numbers and extensions are rejected. This version keeps the repository on Go 1.24; v2.0.11 raises the library's Go directive to 1.25.
- OTP: six digits from `crypto/rand`, five-minute expiry, sixty-second resend cooldown and five attempts. A challenge verifier is HMAC-SHA-256 over challenge ID and code using an owner-managed pepper. PostgreSQL stores only the 32-byte verifier, not the code.
- Challenge issuance limits: three requests per phone/minute and ten per source IP/minute. Verification limits: ten attempts per challenge/minute, thirty per IP/minute and twenty per device/minute where supplied. Rate-limit keys are HMAC digests, not raw phone/IP/device identifiers; stale buckets are pruned after 24 hours when new buckets are created.
- Delivery is provider-neutral. The fake provider is test-only. The Kavenegar adapter uses an eight-second HTTP timeout, does not follow redirects, bounds response reads and returns generic errors. It is activated only when `GHIF_AUTH_ENABLED=true` and the owner supplies the API key and template. No credentials or real SMS calls are used by CI.
- Auth is disabled by default. Enabling it requires PostgreSQL, separate base64 OTP and refresh peppers, an Ed25519 seed/private key, key ID, issuer, audience and owner-provided Kavenegar configuration. There are no secret defaults.
- Access tokens are EdDSA JWTs with `kid`, issuer, audience, subject, session ID, JTI, issued-at, not-before and a 15-minute expiry. The parser allows only EdDSA and validates signature, key ID, issuer, audience and expiry. The current implementation configures one active signing key; multi-key verification/rotation is deferred and must be designed before rotating production keys.
- Refresh tokens contain 256 bits of random material, are returned once, and are persisted only as HMAC digests. Session lifetime is 30 days. Rotation consumes the old token and inserts its replacement transactionally. Reuse revokes the entire token family.
- Device IDs are scoped to a user with a unique (user_id, client_device_id) constraint. Device revocation and session revocation commit together; all device queries are scoped by the authenticated subject.
- Identity endpoints are mounted only when auth is enabled: `POST /v1/auth/otp/challenges`, `POST /v1/auth/otp/verify`, `POST /v1/auth/refresh`, `POST /v1/auth/logout`, `POST /v1/devices`, `GET /v1/devices`, and `DELETE /v1/devices/{deviceID}`. Bodies are capped at 16 KiB, unknown JSON fields are rejected, and token responses use `Cache-Control: no-store`.
- Kavenegar delivery and identity routes are not enabled in CI. Tests use an in-memory fake provider and ephemeral test keys. No OTP, refresh token, signing key, provider key, full phone or raw IP is logged.

## Current implementation gaps

- No multi-key JWT verification/rotation keyring yet; use one stable owner-managed Ed25519 key until a rotation protocol is added.
- Account deletion, user export, consent/audit events, and broader retention workflows are not part of this increment.
- Kavenegar is the only concrete delivery adapter; other providers can implement `OTPDelivery` without changing the domain service.
- Device metadata is intentionally minimal; there is no device fingerprinting or cross-user lookup.
