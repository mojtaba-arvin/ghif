# Remote Vault deletion receipt digests

Ghif stores only a digest of a deletion receipt. It never stores the raw receipt.

## New records

When the Remote Vault adapter is enabled, new account-deletion requests store
`HMAC-SHA-256` over a domain-separated receipt value using the dedicated
`GHIF_REMOTE_VAULT_RECEIPT_HMAC_KEY`. The receipt key is independent from
access-token, refresh-token, OTP, cursor, tombstone and provider keys. The row
records `receipt_hash_version=hmac-sha256-v1` and the configured key ID.
Comparisons use constant-time digest comparison.

Configure:
- `GHIF_REMOTE_VAULT_RECEIPT_ACTIVE_KEY_ID`: a non-secret identifier (1–32
  ASCII letters, digits, dot, underscore or hyphen).
- `GHIF_REMOTE_VAULT_RECEIPT_HMAC_KEY`: base64 encoding of at least 32
  cryptographically random bytes.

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

The keyring is bounded to four entries. Unknown/retired key IDs fail closed. Emergency compromise requires removing the compromised key from the keyring; receipts bound to it become unavailable and require the documented account-recovery path. Keep backups and disaster-recovery copies consistent with the key-retention policy. The Remote Vault adapter remains disabled by default and startup requires an explicit active key present in the owner-provided keyring.

## Receipt polling and invalid-attempt controls

- Receipt status polling is limited to 60 requests per client IP per minute and
  30 requests per canonical receipt per minute.
- Malformed, non-canonical and unknown receipt attempts share the same external
  `401 UNAUTHENTICATED` response and are limited to 10 attempts per client IP
  per minute.
- Unauthenticated replay requests share the status-polling limits. Authenticated
  deletion requests are not blocked by the replay limiter.
- Rate-limited requests return `429 RATE_LIMITED` with `Retry-After: 60`.
- Rate-limit identifiers are HMAC-derived with the OTP pepper and a
  domain-separated purpose. The database stores only the bucket type, a
  32-byte keyed digest, a one-minute count and timestamps; raw IP addresses,
  receipts, tokens and account identifiers are not stored or logged.
- Counters saturate at the configured threshold plus one, so continued limited traffic cannot overflow the integer counter.
- Buckets older than 24 hours are pruned during rate-limit updates. Operators
  can inspect recent activity without exposing identifiers:

  ```sql
  SELECT bucket_type, request_count, window_started_at, updated_at
  FROM remote_vault_receipt_rate_limits
  WHERE updated_at > now() - interval '24 hours'
  ORDER BY updated_at DESC;
  ```

## Remaining security work

The current slice implements per-IP and per-canonical-receipt polling
limits plus per-IP invalid-attempt limits. It does not yet implement the
contract-required per-network and global limits, adaptive throttling, security
telemetry or alerting. The full upstream CRY-001..016 live vector suite is also
outstanding. The single-key receipt design does not support overlapping keys
or rotation. Provider erasure and backup expiry require independent evidence.
Keep contract gate #20 and Ghif issue #193 open until all of these controls,
the complete vectors, reviewed key lifecycle and external retention evidence
are independently verified.
