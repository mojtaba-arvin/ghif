# External deletion tombstone register

The signed tombstone register is an independent recovery input. It must be stored outside the PostgreSQL and object-store backup failure domains. Do not place the register, signing private key, or HMAC key in a database dump, MinIO bucket, Git repository, CI artifact, or application log.

## Verify before restore

The verification command is intentionally read-only. It validates the complete append-only sequence, event hashes, Ed25519 signatures, and event schema, then prints aggregate counts only.

Required operator environment:

- `GHIF_TOMBSTONE_REGISTER_PATH`: mounted path to the externally preserved JSONL register.
- `GHIF_TOMBSTONE_PUBLIC_KEY`: base64-encoded Ed25519 public key corresponding to the register signing key.

Run:

```sh
GHIF_TOMBSTONE_REGISTER_PATH=/secure/recovery/deletions.jsonl GHIF_TOMBSTONE_PUBLIC_KEY="$TOMBSTONE_PUBLIC_KEY" go run ./cmd/ghif-tombstones verify
```

The command exits non-zero when the path is missing, the key is invalid, the source cannot be read, the event sequence/hash chain is inconsistent, or a signature/schema check fails. It never creates a missing register and never prints opaque account, recording, or hold references.

## Important limitation

Verification is a preflight primitive, not restore reconciliation. It does not mutate PostgreSQL or MinIO, apply deletion events, restore legal holds, or issue a signed reconciliation receipt. Operators must continue to keep API ingress and workers stopped after restoring a pre-deletion backup until the complete plan/apply replay implementation and recovery acceptance tests are delivered. Do not mark a restore reconciled based only on this command.

## Key handling

- Keep the Ed25519 private signing key and HMAC identifier key in an operator-controlled secret manager or offline recovery key store.
- Distribute the public verification key separately from the register and from the database/object-store backup.
- Restrict write access to the register; preserve immutable/offline copies and test recovery of both the register and verification key.
- Key rotation requires a versioned key identifier and explicit multi-key verification support; do not silently replace the key for an existing register.
