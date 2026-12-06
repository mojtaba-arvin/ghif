# External deletion tombstone register

The signed tombstone register is an independent recovery input. It must be stored outside the PostgreSQL and object-store backup failure domains. Do not place the register, signing private key, or HMAC key in a database dump, MinIO bucket, Git repository, CI artifact, or application log.

## Runtime write-before-delete integration

The application can append account-deletion, direct-recording-deletion and scheduled-retention events before the corresponding PostgreSQL transaction mutates local state. Enable this opt-in path by setting all three runtime variables:

- `GHIF_TOMBSTONE_REGISTER_PATH`: durable local path to the register file. The parent directory must already exist and be operator-controlled.
- `GHIF_TOMBSTONE_SIGNING_PRIVATE_KEY`: base64-encoded 32-byte Ed25519 seed or 64-byte Ed25519 private key.
- `GHIF_TOMBSTONE_IDENTIFIER_HMAC_KEY`: base64-encoded random key of at least 32 bytes.

All three variables are required together. If append, chain verification, file locking or `fsync` fails, the database transaction is rolled back and the destructive operation fails closed. Repeating the same intent is idempotent. The register contains only signed events and HMAC-derived opaque identifiers; it never stores canonical account/recording IDs or content.

This write hook is not a restore apply engine. Operator hold create/release is integrated through #111 and appends the signed event before the database transaction. New register events use schema v2: hold creation includes the validated SHA-256 external-reference hash and creator role; hold release includes the releasing operator role. The matching opaque hold reference is persisted in `recording_retention_exceptions.register_hold_ref`, so a restore can regenerate a local row UUID without changing the signed register identity. Raw case references and person identities are never stored. The verifier accepts existing v1 and new v2 events without rewriting history. A v1 active hold without the new evidence metadata is verifiable but requires manual recovery and blocks destructive replay. The read-only plan (#115), signed receipt ledger and receipt-chain verification are implemented. The #116 branch adds a core apply coordinator that revalidates the exact backup checkpoint and plan hash and a helper that verifies receipt coverage of the current register head. The concrete PostgreSQL/MinIO target, operator apply CLI, API/worker startup wiring and restore drill (#117) remain outstanding. Do not treat a successful append, register verify or receipt-chain verify as proof that an older restore has been reconciled.

## Verify before restore

The verification command is intentionally read-only. It validates the complete append-only sequence, event hashes, Ed25519 signatures, and event schema, then prints aggregate counts only.

Required operator environment:

- `GHIF_TOMBSTONE_REGISTER_PATH`: mounted path to the externally preserved JSONL register.
- `GHIF_TOMBSTONE_PUBLIC_KEY`: base64-encoded Ed25519 public key corresponding to the register signing key.

The API image includes the standalone operator binary. The default Compose configuration stores it in a dedicated named volume; production deployments can mount a separate disk with `compose.tombstone-volume.yaml` as described in [ACCOUNT_DELETION.md](ACCOUNT_DELETION.md). Derive the public key from the configured private seed without printing the private key:

```sh
docker compose exec -T api /ghif-tombstones public-key
```

Set the printed value as `GHIF_TOMBSTONE_PUBLIC_KEY` in the operator environment, recreate the API service, then verify:

```sh
docker compose exec -T api /ghif-tombstones verify
```

Operator hold lifecycle commands are documented in [ACCOUNT_DELETION.md](ACCOUNT_DELETION.md). They require `GHIF_DATABASE_URL`, the register path, signing key and identifier HMAC key in the API container. Create/release appends the signed event before committing the corresponding database transaction; an identical retry is safe after an interrupted commit.

The command exits non-zero when the path is missing, the key is invalid, the source cannot be read, the event sequence/hash chain is inconsistent, or a signature/schema check fails. It never creates a missing register and never prints opaque account, recording, or hold references.

## Important limitation

Register verification is a preflight primitive, not restore reconciliation. It does not mutate PostgreSQL or MinIO, apply deletion events, or restore legal holds. Receipt-chain verification is available separately, and the #116 library helper checks that the latest receipt covers the current register head; neither is yet wired as an API/worker startup gate. Operators must keep ingress and workers stopped after restoring a pre-deletion backup until the concrete apply target, operator command, startup gate and recovery acceptance tests are delivered. Do not mark a restore reconciled based only on these verification commands.

## Key handling

- Keep the Ed25519 private signing key and HMAC identifier key in an operator-controlled secret manager or offline recovery key store.
- Distribute the public verification key separately from the register and from the database/object-store backup.
- Restrict write access to the register; preserve immutable/offline copies and test recovery of both the register and verification key.
- Key rotation requires a versioned key identifier and explicit multi-key verification support; do not silently replace the key for an existing register.
