# Container deployment

GHif publishes two OCI images from one pinned Go source revision:
- API: `ghcr.io/mojtaba-arvin/ghif-api`
- Worker: `ghcr.io/mojtaba-arvin/ghif-worker`

Images target `linux/amd64` and `linux/arm64`. The publish workflow attaches BuildKit SBOM/provenance and GitHub build attestations. Use immutable SHA-256 digests for deployments; `main` and `sha-<commit>` tags are discovery aliases, not deployment locks. There is no current SemVer product release or GitHub Release; see [release policy](operations/RELEASE_POLICY.md).

## Standalone local Compose

For a local GHif-only stack:

```sh
cp .env.example .env
docker compose up -d --build
curl --fail http://localhost:8080/healthz
curl --fail http://localhost:8080/readyz
```

This starts GHif API, PostgreSQL and MinIO. Authentication and processing are disabled by default. To run the standalone worker, configure the operator-owned VoxPipe OIDC service identity and tenant mapping in an untracked secret source, then:

```sh
docker compose --profile processing up -d --build worker
```

This standalone worker profile is distinct from the integrated GHif + VoxPipe product stack. For real local transcription with an automatically provisioned local identity and isolated VoxPipe service token, use [local product quickstart](operations/local-product-quickstart.md).

## Deploying immutable GHif images

The production override replaces GHif build targets with required immutable image references and selects `GHIF_RUNTIME_MODE=production` and `GHIF_AUTH_ENABLED=true`:

```sh
export GHIF_API_IMAGE='ghcr.io/mojtaba-arvin/ghif-api@sha256:<api-digest>'
export GHIF_WORKER_IMAGE='ghcr.io/mojtaba-arvin/ghif-worker@sha256:<worker-digest>'
docker compose -f compose.yaml -f compose.production.yaml config
docker compose -f compose.yaml -f compose.production.yaml pull api worker
docker compose -f compose.yaml -f compose.production.yaml up -d --no-build
```

The base Compose file still defines local PostgreSQL and MinIO containers and their named volumes. Therefore this command is an image-pinned self-hosted Compose example, **not a complete managed-infrastructure production deployment**. Before production traffic, adapt the Compose deployment or provide an equivalent orchestrator configuration for the operator's durable PostgreSQL and S3-compatible object store, private networking, TLS/ingress, secret injection, monitoring, backup schedule and restore access. Do not expose databases or MinIO publicly. Do not assume the default example credentials are safe.

### Required production configuration

Production runtime validation requires:
- `GHIF_RUNTIME_MODE=production` and `GHIF_AUTH_ENABLED=true`.
- PostgreSQL and complete S3-compatible object-store configuration.
- Independent 32-byte base64 OTP and refresh-token peppers.
- Ed25519 access-token private key (32-byte seed or 64-byte private key), key ID, issuer and audience.
- Absolute HTTPS `GHIF_AUTH_JWKS_URL` for the trusted issuer's public verification keys.
- `GHIF_OTP_PROVIDER=kavenegar` with `GHIF_KAVENEGAR_API_KEY` and `GHIF_KAVENEGAR_TEMPLATE`, unless another provider is explicitly implemented and supported.
- For the worker: HTTPS VoxPipe base URL, OIDC token URL, client ID/secret, issuer, audience, tenant UUID mapping and the exact least-privilege scopes required by the worker.

Use a secret manager or protected runtime environment. Never commit secret values, include them in logs, or copy local-product ephemeral secrets into production. Local OTP is prohibited in production. Kavenegar adapter implementation does not prove that a particular API key/template can deliver SMS; verify delivery in an owner-controlled test account before enabling user traffic.

### Deployment sequence

1. Select the exact GHif source revision and read the publish workflow summary for both image digests. Verify SBOM, provenance and GitHub attestations.
2. Provision durable PostgreSQL and S3-compatible storage, private networking, TLS ingress, secret injection, monitoring and encrypted off-host backups.
3. Configure and validate production identity/JWKS and OTP delivery. Keep the processing worker disabled until its OIDC service identity, tenant mapping and VoxPipe Consumer API access are tested.
4. Back up PostgreSQL and object storage at a consistent recovery point before upgrade. Keep metadata and object snapshots paired.
5. Deploy the API image by digest. Verify migrations, `/healthz`, `/readyz`, authentication and a synthetic upload/retrieval before enabling processing.
6. Deploy the worker by digest only after API/database health and provider connectivity are verified. Observe queue, retry and result state.
7. Record source SHA, image digests, attestation links, database backup ID, object snapshot ID and rollout/rollback procedure.

## Upgrade and rollback

1. Record currently deployed API/worker digests and source SHA.
2. Take a consistent PostgreSQL backup and object-store snapshot/version checkpoint.
3. Deploy the new API digest first and verify migrations and health/readiness.
4. Deploy the matching worker digest only after the API and dependencies are healthy.
5. For an application rollback, stop the worker and restore the previous API/worker digests. Do not automatically run down-migrations; schema rollback can destroy data or be incompatible with newer writes.
6. If a migration is not backward-compatible, restore PostgreSQL and object storage together to the pre-upgrade recovery point before starting the previous binaries. Never restore only one side of the metadata/object pair.

`docker compose down` preserves named volumes. `docker compose down -v` destroys them and is not a production cleanup command. CI restore drills are not a measured production RPO/RTO.

## Verify image manifests

```sh
docker buildx imagetools inspect ghcr.io/mojtaba-arvin/ghif-api:main
docker buildx imagetools inspect ghcr.io/mojtaba-arvin/ghif-worker:main
```

Use the digest shown by the publication workflow for deployment, not the tag printed by this inspection.
