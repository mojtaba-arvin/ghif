# Remote Vault deletion receipt digests

Ghif stores only a digest of a deletion receipt. It never stores the raw receipt.

## New records

When the Remote Vault adapter is enabled, new account-deletion requests store
`HMAC-SHA-256` over a domain-separated receipt value using the active key
selected by `GHIF_REMOTE_VAULT_RECEIPT_ACTIVE_KEY_ID` from the dedicated
`GHIF_REMOTE_VAULT_RECEIPT_KEYS` keyring. The receipt key is independent from
access-token, refresh-token, OTP, cursor, tombstone and provider keys. The row
records `receipt_hash_version=hmac-sha256-v1` and the configured key ID.
Comparisons use constant-time digest comparison. The legacy
`GHIF_REMOTE_VAULT_RECEIPT_HMAC_KEY` is a single-key compatibility input only.

Configure the bounded keyring (preferred):
- `GHIF_REMOTE_VAULT_RECEIPT_ACTIVE_KEY_ID`: the non-secret ID used for newly
  issued receipts (1–32 ASCII letters, digits, dot, underscore or hyphen).
- `GHIF_REMOTE_VAULT_RECEIPT_KEYS`: semicolon-separated `key-id:base64-key`
  entries, with one active key plus up to three verify-only overlap keys. Each
  key must decode to at least 32 cryptographically random bytes.

The legacy `GHIF_REMOTE_VAULT_RECEIPT_HMAC_KEY` is accepted only as a
single-key compatibility input. Do not configure it together with the keyring
variable.

Generate the key outside the repository and secret manager used for production
deployment. Never commit it, put it in an Issue, or reuse another Ghif key.

## Legacy transition

Rows created before migration `000036_remote_vault_receipt_hmac` retain
their existing unkeyed SHA-256 digest and are marked `sha256-v0` by the
migration default. The original receipt bytes are not available, so Ghif does
not attempt to re-hash or rewrite those rows. Status lookup, replay and
idempotent retries accept the legacy digest only for those existing records.
New requests in an adapter-enabled deployment use HMAC-SHA-256.

## Key lifecycle and rotation

Configure:
- `GHIF_REMOTE_VAULT_RECEIPT_ACTIVE_KEY_ID`: the key ID used for newly created receipts.
- `GHIF_REMOTE_VAULT_RECEIPT_KEYS`: semicolon-separated `key-id:base64-key` entries, with at most four keys. Each key must decode to at least 32 bytes.
- The legacy `GHIF_REMOTE_VAULT_RECEIPT_HMAC_KEY` remains accepted only as a single-key compatibility input. Do not configure it together with the keyring variable.

The active key is used for every new receipt. All configured keys are verification-only candidates for existing records, selected by the immutable `receipt_hash_key_id` stored with each row. During planned rotation, add the new key and make it active while retaining every previous key. Remove an old key only after every receipt associated with it has expired or has been explicitly invalidated through an approved recovery process. Since raw receipts are never stored, old HMAC digests cannot be re-keyed.

The keyring is bounded to four entries (one active plus up to three verify-only keys). The active key issues new receipts; the persisted key ID selects the verification key for existing rows. Unknown/retired key IDs fail closed. Emergency compromise requires removing the compromised key from the keyring; receipts bound to it become unavailable and require the documented account-recovery path. Keep backups and disaster-recovery copies consistent with the key-retention policy. The Remote Vault adapter remains disabled by default and startup requires an explicit active key present in the owner-provided keyring.

## Receipt polling and invalid-attempt controls

- Receipt status polling is limited to 60 requests per client IP, 30 requests
  per canonical receipt, 300 requests per network and 6,000 requests globally
  per minute. Network buckets use IPv4 `/24` and IPv6 `/64` prefixes.
- A receipt digest is bound to exactly one deletion operation and subject. Reusing the same canonical receipt for another subject is rejected as an invalid receipt before tombstone, session, or deletion-state mutations; a transaction-scoped advisory lock serializes cross-subject reuse across concurrent requests and key versions.
- Malformed, non-canonical and unknown receipt attempts share the same external
  `401 UNAUTHENTICATED` response and are limited to 10 attempts per client IP,
  50 per network and 1,000 globally per minute.
- Unauthenticated replay requests share the status-polling limits. Authenticated
  deletion requests are not blocked by the replay limiter.
- Ordinary bucket limits return `429 RATE_LIMITED` with `Retry-After: 60`.
  Repeated invalid attempts trigger an adaptive per-IP/per-network block that
  doubles from 60 seconds up to 900 seconds, with a bounded failure streak.
- Rate-limit identifiers are HMAC-derived with the OTP pepper and a
  domain-separated purpose. The database stores only the bucket type, a
  32-byte keyed digest, a one-minute count and timestamps; raw IP addresses,
  receipts, tokens and account identifiers are not stored or logged.
- Counters saturate at the configured threshold plus one, so continued limited traffic cannot overflow the integer counter.
- Rate-limit buckets older than 24 hours are pruned during rate-limit updates
  and by the cancellable hourly security-retention worker. Pseudonymous
  security-event rows are retained for 30 days. Operators can inspect recent
  activity without exposing identifiers:

  ```sql
  SELECT bucket_type, request_count, window_started_at, updated_at
  FROM remote_vault_receipt_rate_limits
  WHERE updated_at > now() - interval '24 hours'
  ORDER BY updated_at DESC;
  ```

## Operator runbook

See [Remote Vault receipt-key operations](REMOTE_VAULT_RECEIPT_KEY_OPERATIONS.md) for the planned-rotation, emergency-compromise, recovery, verification and incident-triage procedures. The runbook documents the signed webhook integration; it does not claim production key custody, destination configuration, successful external delivery or an incident drill.

## Current implementation and remaining acceptance

Ghif PR #252 merged at `0b16ca9ab95cae493e644a3453fd299fccb9787b` from exact
head `0c20b343e2767921fed0f4d439589f7fc5dad151`. It adds per-network and global
status/invalid-receipt limits, escalating adaptive throttling,
distributed-guessing detection, pseudonymous security events, bounded
event/counter retention and a cancellable retention worker. Exact-head policy
run [#49055387305](https://github.com/mojtaba-arvin/ghif/actions/runs/49055387305)
and disposable Kotlin/Swift adapter run
[#49055387323](https://github.com/mojtaba-arvin/ghif/actions/runs/49055387323)
passed.

See [CRY_CONFORMANCE_MATRIX.md](CRY_CONFORMANCE_MATRIX.md) for the current vector-to-test mapping. Go integration coverage now exercises canonical receipt decoding, keyed digest persistence, cross-subject binding, per-IP/receipt/network/global abuse controls, adaptive throttling, receipt-key overlap/retirement, and cursor tamper/scope/expiry/rotation. The live Kotlin/Swift adapter workflow remains a separate evidence layer and does not yet execute the CRY vector IDs.

Remaining: CRY-008 emergency-compromise audit and operator drill, production webhook destination configuration and successful delivery evidence, and operator-owned key custody; CRY-016 edge proxy/load-balancer redaction proof; explicit CRY vector execution through Kotlin and Swift adapters with per-vector counts. Provider erasure and backup expiry require separate authoritative evidence. Provider erasure and backup expiry require separate authoritative evidence. Keep contract gate #20 and Ghif issue #193 open; these implementation tests are not Production Acceptance or stable-v1 approval.


Historical exact-main adapter run [#49063167533](https://github.com/mojtaba-arvin/ghif/actions/runs/49063167533) passed 50/50 applicable cases in Kotlin and 50/50 in Swift at the SHA recorded in that run. It did not execute CRY-001..016 and is not evidence for the current main SHA or receipt-cryptography Production Acceptance. Use the exact source SHA, contract SHA and immutable image digests recorded in each subsequent live-conformance run.
