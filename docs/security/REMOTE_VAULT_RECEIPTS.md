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

## Key lifecycle limitation

The current implementation supports one active receipt HMAC key only. It does
not support overlapping keys or key rotation. Changing the key or key ID while
HMAC-backed deletion rows remain will make those receipts unresolvable; keep
the exact key material and ID backed up and unchanged. Startup requires an
explicit key and ID and fails closed if either is missing. Do not rotate until
a reviewed key-ring and row-key-ID lookup design is implemented.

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
