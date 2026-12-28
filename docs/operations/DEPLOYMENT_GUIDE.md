# Production deployment checklist

This guide separates what is implemented in GHif from infrastructure and acceptance that the operator must supply. The Compose production override pins GHif images and selects production runtime/auth settings; it does not provision a production platform.

## Before deployment

- Select an exact GHif source SHA and the matching API and worker OCI digests from the successful [container publication workflow](https://github.com/mojtaba-arvin/ghif/actions/workflows/publish-containers.yml).
- Verify both image attestations, SBOM and provenance. Keep the workflow run, source SHA and digests in the deployment record.
- Provision PostgreSQL with durable encrypted storage and tested backups.
- Provision an S3-compatible object store with durable storage, private access, encryption and a tested backup/versioning policy.
- Provide private service networking, TLS ingress/reverse proxy, DNS, firewalling, log/metric collection and alerting.
- Establish secret-manager injection and key custody/rotation. Never use `.env.example` values as production secrets.
- Define recovery objectives and test paired PostgreSQL/object-store restore plus tombstone reconciliation before serving real users.

## Runtime and identity configuration

Set the image variables to immutable digests:

```sh
GHIF_API_IMAGE='ghcr.io/mojtaba-arvin/ghif-api@sha256:<api-digest>'
GHIF_WORKER_IMAGE='ghcr.io/mojtaba-arvin/ghif-worker@sha256:<worker-digest>'
```

Production API configuration must include:
- `GHIF_RUNTIME_MODE=production`
- `GHIF_AUTH_ENABLED=true`
- `GHIF_AUTH_OTP_PEPPER` and `GHIF_AUTH_REFRESH_PEPPER`: independent 32-byte secrets encoded as base64.
- `GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY`: Ed25519 seed (32 bytes) or private key (64 bytes), base64 encoded.
- `GHIF_AUTH_ACCESS_TOKEN_KEY_ID`, `GHIF_AUTH_ISSUER`, `GHIF_AUTH_AUDIENCE`.
- `GHIF_AUTH_ACCESS_TOKEN_VERIFY_KEYS` where multiple/overlapping verification keys are required.
- `GHIF_AUTH_JWKS_URL`: absolute HTTPS URL without userinfo, query or fragment. Production auth fails startup without it.
- `GHIF_OTP_PROVIDER=kavenegar`, `GHIF_KAVENEGAR_API_KEY` and `GHIF_KAVENEGAR_TEMPLATE` for the implemented SMS adapter.

The Kavenegar adapter is implemented, but actual delivery depends on the operator's account, API key, template configuration and destination policy. Verify it in an owner-controlled test account before user rollout. GHif CI and the disposable product stack do not send real SMS. The local OTP file provider is permitted only in local runtime.

For the worker, configure the operator-managed VoxPipe OIDC service identity: HTTPS VoxPipe base URL and token URL, client ID/secret, issuer, audience, tenant UUID mapping and least-privilege scopes. Do not forward end-user JWTs or use local product bearer tokens in production. Keep the worker disabled until the credentials and tenant mapping have been verified against the target VoxPipe deployment.

## Compose deployment caveat

`compose.production.yaml` is an override for `compose.yaml`. It swaps GHif build targets for required immutable images and enables production auth. The base file still defines local PostgreSQL and MinIO services, local named volumes and loopback port mappings. Therefore the following is an image-pinned self-hosted Compose example, not a turnkey managed-database/object-store deployment:

```sh
docker compose -f compose.yaml -f compose.production.yaml config
docker compose -f compose.yaml -f compose.production.yaml pull api worker
docker compose -f compose.yaml -f compose.production.yaml up -d --no-build
```

Before production use, create a site-specific Compose override or equivalent deployment manifest that routes GHif to the operator's durable PostgreSQL and S3-compatible object store, removes unneeded local infrastructure services/ports, injects secrets securely, and configures TLS/ingress and monitoring. Validate the fully rendered deployment configuration and do not expose PostgreSQL or MinIO publicly. The repository does not currently ship a one-size-fits-all managed infrastructure manifest.

## Rollout and verification

1. Back up PostgreSQL and object storage at a consistent recovery point.
2. Deploy the API digest and verify container health, `GET /healthz`, `GET /readyz`, migrations and identity/JWKS readiness.
3. Run an authorized synthetic recording upload, media retrieval and deletion check in a dedicated test tenant.
4. Enable and deploy the worker only after API/database/storage health and VoxPipe service identity/tenant mapping pass.
5. Verify processing status and complete transcript retrieval through GHif; do not treat a VoxPipe completed state alone as GHif success.
6. Verify logs and metrics are redacted and alerts reach the configured operator receiver.
7. Record the deployed source SHA, API/worker digests, attestations, database backup ID, object-store snapshot ID, config revision and rollback target.

## Upgrade, rollback and recovery

- Deploy API before worker and keep the worker disabled during schema-sensitive changes until the API/database are healthy.
- Do not automatically run down-migrations during rollback. If a migration is not backward compatible, restore PostgreSQL and object storage together from the same recovery point.
- Follow [Backup/restore](BACKUP_RESTORE.md) and [Restore reconciliation](RESTORE_RECONCILIATION.md). When restore reconciliation is required, the signed tombstone receipt/current register head must verify before API and worker startup.
- A successful CI restore drill is not production RPO/RTO evidence. Record measured production restore times and data-loss windows from the target environment.

## Explicit non-claims

A successful image build or local E2E does not prove production SMS delivery, production OIDC identity, external-provider dispatch, provider-side erasure, off-host backup expiry, production RPO/RTO, incident-response readiness or native iOS acceptance. Track these independently and do not mark them complete without target-environment evidence.
