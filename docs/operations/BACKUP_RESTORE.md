# Backup and restore runbook

This is an operator procedure for a self-hosted Ghif deployment using PostgreSQL and an S3-compatible object store. It is not a measured recovery guarantee. RPO/RTO remain unspecified until the automated restore drill in Issue #49 has passed and its elapsed times are recorded.

## Recovery invariants

- PostgreSQL is authoritative for identities, sessions, devices, recording metadata, upload state, cleanup jobs and processing metadata.
- Audio bytes live in the configured object store. A database-only backup is not a complete Ghif backup.
- Restore PostgreSQL and the object store from the same quiesced backup window. Never point a restored database at a bucket that has continued to accept writes since the snapshot.
- Keep the database/object-store pair private. Backups contain personal data and audio; encrypt them before copying off the host and restrict access to the backup operator.
- Do not put credentials, access tokens, OTP values, audio samples or production dumps in Git, CI artifacts or issue comments.

## Prerequisites

- A tested PostgreSQL client compatible with the deployed PostgreSQL major version (pg_dump, pg_restore).
- MinIO Client (mc) configured for the deployment's S3-compatible endpoint.
- Sufficient local disk space for a full database dump and a complete copy of the media bucket.
- A protected backup directory with restrictive permissions.

Load the local example environment only for a local development stack:

~~~sh
set -a
. ./.env
set +a
~~~

For production, obtain database and object-store credentials from the deployment's secret manager. Do not copy production secrets into a shell transcript or backup manifest.

## Create a consistent backup

1. Put the deployment into maintenance mode at the ingress/load balancer and stop accepting new uploads.
2. Stop the Ghif API and every process that can mutate database rows or object bytes, including recording cleanup and any enabled processing worker. Wait for in-flight requests and jobs to finish. Do not stop PostgreSQL or MinIO.
3. Create a private, timestamped directory:

   ~~~sh
   umask 077
   BACKUP_ROOT="${BACKUP_ROOT:-./backups}"
   BACKUP_ID="$(date -u +%Y%m%dT%H%M%SZ)"
   BACKUP_DIR="$BACKUP_ROOT/$BACKUP_ID"
   mkdir -p "$BACKUP_DIR/objects"
   chmod 700 "$BACKUP_ROOT" "$BACKUP_DIR"
   ~~~

4. Dump PostgreSQL in custom format:

   ~~~sh
   docker compose exec -T postgres pg_dump -U ghif -d ghif --format=custom --no-owner > "$BACKUP_DIR/postgres.dump"
   test -s "$BACKUP_DIR/postgres.dump"
   ~~~

   For a non-Compose deployment, use pg_dump --format=custom with the configured database connection and direct output to the protected backup directory.

5. Mirror the complete media bucket. Configure mc against the exact production endpoint and bucket; this example is for the local Compose stack:

   ~~~sh
   mc alias set ghif-local http://localhost:9000 "$GHIF_S3_ACCESS_KEY" "$GHIF_S3_SECRET_KEY"
   mc mirror --overwrite --preserve "ghif-local/$GHIF_S3_BUCKET" "$BACKUP_DIR/objects"
   ~~~

6. Record checksums and a non-secret manifest:

   ~~~sh
   (cd "$BACKUP_DIR" && find postgres.dump objects -type f -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS)
   printf 'backup_id=%s\ncreated_at_utc=%s\ndatabase_format=pg_dump-custom\nbucket=%s\n' \
     "$BACKUP_ID" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$GHIF_S3_BUCKET" > "$BACKUP_DIR/MANIFEST"
   chmod 600 "$BACKUP_DIR/SHA256SUMS" "$BACKUP_DIR/MANIFEST"
   ~~~

7. Verify the checksum file, encrypt the complete directory/archive with an owner-controlled key, and copy it to a separate protected failure domain. Keep the encryption key separate from the backup. Do not resume writes until both database and object-store copies have completed successfully.

A failed database dump or object mirror invalidates the whole backup set. Do not label a partial set as recoverable.

The preserve flag is required: Ghif verifies the stored SHA-256 user metadata on object HEAD before streaming media. A byte-for-byte copy that drops object user metadata is not a valid Ghif restore.

## Restore into an isolated environment

**Destructive operation:** the following procedure replaces the target database and bucket contents. Never run it against a live deployment or a bucket containing data that must be retained.

1. Provision an isolated restore target with the same supported Ghif release, PostgreSQL major version, schema migration set and S3-compatible behavior. Use fresh database and object-store volumes.
2. Decrypt the backup into a private directory and verify it before restore:

   ~~~sh
   cd "$BACKUP_DIR"
   sha256sum --check SHA256SUMS
   ~~~

3. Start only the target PostgreSQL and object-store services. Keep Ghif API and workers stopped.
4. Recreate the target database and restore the custom dump. Adapt the service name/user/database for non-Compose deployments:

   ~~~sh
   docker compose exec -T postgres dropdb --if-exists -U ghif ghif
   docker compose exec -T postgres createdb -U ghif ghif
   docker compose exec -T postgres pg_restore -U ghif -d ghif --no-owner --exit-on-error < "$BACKUP_DIR/postgres.dump"
   ~~~

5. Configure mc for the isolated target endpoint. Ensure the target bucket is empty before mirroring; do not use a production alias by mistake:

   ~~~sh
   mc alias set ghif-restore http://localhost:9000 "$GHIF_S3_ACCESS_KEY" "$GHIF_S3_SECRET_KEY"
   mc rb --force "ghif-restore/$GHIF_S3_BUCKET"
   mc mb "ghif-restore/$GHIF_S3_BUCKET"
   mc mirror --overwrite --preserve "$BACKUP_DIR/objects" "ghif-restore/$GHIF_S3_BUCKET"
   ~~~

6. Apply only migrations required by the restored release, then validate the restored data before starting the API:
   - make migrate-up must complete without schema errors.
   - Database integrity checks and representative row counts must match the backup manifest/drill fixture.
   - For every restored recording fixture, the referenced object must exist and its observed size and SHA-256 must match PostgreSQL metadata.
   - No recording with missing or mismatched bytes may be exposed as uploaded/eligible for processing.
   - Cleanup and processing leases must be inspected; do not replay stale work blindly.
7. Start the API with processing disabled, verify /healthz and /readyz, and exercise authenticated metadata and media retrieval using test identities only.
8. Enable workers only after their recovery behavior and external provider configuration have been reviewed. Resume ingress only after all checks pass.

## Privacy reconciliation after restore

For the current fail-closed operator sequence and implementation status, see [RESTORE_RECONCILIATION.md](RESTORE_RECONCILIATION.md).

A paired backup is a point-in-time snapshot, not a deletion-propagation mechanism. If an account or recording was deleted after the backup timestamp, restoring that older database/object-store pair can resurrect its identity metadata, audio and transcript result. The current restore drill does not have an independent, external deletion-tombstone replay service.

Until that capability exists:

- Keep an encrypted, access-controlled operator deletion register outside the Ghif database/object-store backup failure domain. Record only the minimum opaque account/recording reference, deletion-request time and completion/pending state; never put phone numbers, transcripts, audio or raw receipts in the register.
- Before a restored instance is exposed to users or workers, reconcile every deletion request newer than the backup timestamp against the restored identities, recordings, processing results, cleanup jobs and provider references. Reapply the deletion workflow in the isolated restore environment.
- Keep processing disabled and ingress closed until reconciliation is complete. If the operator cannot establish the post-backup deletion set, do not expose the restored instance as privacy-safe.
- Provider erasure and retention exceptions must be reconciled separately; a local restore or cleanup receipt is not evidence of provider-side erasure.

When the runtime tombstone writer is configured, account deletion, direct recording deletion and scheduled retention append signed, HMAC-pseudonymized events to `GHIF_TOMBSTONE_REGISTER_PATH` before their database mutations. The register and its signing/HMAC keys must be stored outside the paired database/object-store backup failure domain. Configure `GHIF_TOMBSTONE_REGISTER_PATH`, `GHIF_TOMBSTONE_SIGNING_PRIVATE_KEY` and `GHIF_TOMBSTONE_IDENTIFIER_HMAC_KEY` together; a missing or unsynced register causes the destructive database transaction to fail closed. Verify the register with `GHIF_TOMBSTONE_REGISTER_PATH=/secure/recovery/tombstones.jsonl GHIF_TOMBSTONE_PUBLIC_KEY="$TOMBSTONE_PUBLIC_KEY" go run ./cmd/ghif-tombstones verify` and the operator-held Ed25519 public key before recovery. This is only the write-before-delete half of #88. The signed hold event format and operator hold create/release integration (#111/#121) are merged. The read-only plan engine (#115), signed receipt ledger and receipt-verification CLI are also merged. The #116 core apply coordinator and current-register-head receipt verifier are being added, but the concrete PostgreSQL/MinIO target, operator apply command and API/worker startup gate are not yet complete. Automatic snapshot extraction and the before-deletion restore harness (#117) remain outstanding. Do not treat a hand-written or incomplete snapshot as recovery evidence. Do not expose the restored instance based on register or receipt-chain verification alone.

This is a documented operational limitation tracked by Ghif #88. The paired restore drill in #49 proves database/object-store consistency for its fixture; it does not prove deletion tombstone replay, backup cryptographic erasure, or production RPO/RTO.

## Upgrade and rollback policy

- Take and verify a fresh paired backup before every schema-changing upgrade.
- Prefer forward migrations. A down migration may discard data and is not a substitute for restoring a verified backup.
- Test rollback against a disposable restore target first. If a release cannot safely roll back, document the forward-recovery procedure before deployment.
- Keep application version, migration version, PostgreSQL major version, object-store endpoint/bucket identity and backup ID together in the release record.
- Do not claim a recovery point or recovery time until the restore drill measures it.

## Drill evidence and release gate

Issue #49 delivers an automated disposable PostgreSQL/MinIO restore drill. The manual steps above are operator guidance only and do not satisfy that acceptance criterion. Record the exact commit, workflow run, fixture counts, object hashes, restore duration and any failure injection in the issue/PR. Never upload production backups or secrets as CI artifacts.

Related: local development (../LOCAL_DEVELOPMENT.md), roadmap (../ROADMAP.md), Issue #49.


## Self-hosted release checklist

Before publishing or upgrading a self-hosted release:

- [ ] Record the exact Ghif release/commit and supported Go/PostgreSQL versions.
- [ ] Review configuration changes and provide an updated, secret-free .env.example.
- [ ] Confirm production secrets are supplied by the operator's secret manager; no example credential is reused in production.
- [ ] Review pending migrations and test them against a disposable copy of the previous supported schema.
- [ ] Take a paired PostgreSQL/object-store backup and verify its checksum before a schema-changing upgrade.
- [ ] Confirm the target object-store endpoint, bucket, permissions and lifecycle policy.
- [ ] Run unit, race, integration and static-analysis checks on the exact release commit.
- [ ] Run health/readiness and authenticated upload/finalize/media-retrieval smoke tests using synthetic test data.
- [ ] Keep optional processing disabled unless a least-privilege provider credential and tenant mapping have been explicitly configured and verified.
- [ ] Review deletion/retention behavior and ensure cleanup workers are healthy.
- [ ] Record the restore-drill workflow evidence from Issue #49; do not infer RPO/RTO from a backup's existence.
- [ ] Decide and document whether rollback is supported for this release. If a down migration is destructive or unsafe, specify forward recovery.
- [ ] Publish upgrade notes, known limitations and the exact recovery procedure with the release.


## Tombstone pre-replay fixture

The pull-request restore drill now creates a separate ephemeral signed register, captures the paired PostgreSQL/MinIO backup, appends recording/account deletion events after that checkpoint, deletes the source rows and object, and restores the older paired backup into isolated resources. It verifies that the register remains outside the backup and that the pre-replay restore would resurrect the deleted fixture. The command labels this explicitly as `pre_replay_resurrection=confirmed` and `replay=not_yet_available`.

This is a negative-control fixture, **not** successful deletion reconciliation and not permission to expose the restored service. The read-only plan (#115), explicit apply and signed receipt (#116), and final restore harness assertions (#117) must prove that replay removes the resurrected data and preserves active holds before #88 can close.
