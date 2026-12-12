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

## Remaining security work

This slice does not implement receipt-status polling rate limits, invalid-receipt
abuse monitoring, or the full upstream CRY-001..016 live vector suite. It does
not prove provider erasure or backup expiry. Keep contract gate #20 and Ghif
issue #193 open until those controls and exact-head evidence are independently
verified.
