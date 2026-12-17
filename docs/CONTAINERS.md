# Production container images

Ghif builds separate API and optional processing-worker images from one pinned Go toolchain and one source revision:

- `ghcr.io/mojtaba-arvin/ghif-api`
- `ghcr.io/mojtaba-arvin/ghif-worker`

The publish workflow runs for pushes to `main` and version tags matching `v*`. Each image is built for `linux/amd64` and `linux/arm64`. It publishes a mutable `main` tag for the default branch, an immutable full-commit `sha-<commit>` tag, and semantic-version tags for version releases. Every published image includes BuildKit SBOM and provenance attestations; GitHub build provenance is also attached to the pushed digest.

Use immutable digests for deployments. A tag is a discovery alias, not a deployment lock. The workflow summary records both image digests and the source commit.

## Local self-hosted deployment

A clean checkout can build the local API image and start the API, PostgreSQL and MinIO without a host Go installation:

```sh
cp .env.example .env
docker compose up -d --build
curl --fail http://localhost:8080/healthz
curl --fail http://localhost:8080/readyz
```

The optional processing worker is separate and disabled by default:

```sh
docker compose --profile processing up -d --build worker
```

Only enable it after configuring the operator-owned VoxPipe HTTPS endpoint, OIDC issuer/audience, tenant mapping and least-privilege client credentials in an external secret store or untracked `.env`. No provider credential belongs in the repository. The worker refuses incomplete configuration and never forwards end-user JWTs.

## Local product stack with published GHif images

The disposable GHif + VoxPipe stack can use already-published GHif API and worker images while continuing to build VoxPipe from its sibling source checkout. This is useful on hosts where the local Docker build environment cannot reliably compile the GHif Go toolchain.

Supply both immutable image digests when starting the stack:

```sh
GHIF_API_IMAGE='ghcr.io/mojtaba-arvin/ghif-api@sha256:<api-digest>' \
GHIF_WORKER_IMAGE='ghcr.io/mojtaba-arvin/ghif-worker@sha256:<worker-digest>' \
python3 scripts/product_dev.py up
```

The two references must be supplied together and must end in a 64-character SHA-256 digest; moving tags are rejected. The product bootstrap applies a dedicated Compose overlay that removes only the GHif API/worker build definitions. It first builds the six VoxPipe services from the sibling checkout (`voxpipe-postgres`, `voxpipe-bootstrap`, `voxpipe-api`, `voxpipe-worker`, `voxpipe-model-init`, and `voxpipe-workflow-worker`), then starts the complete stack with builds disabled so Docker does not rebuild the pinned GHif images. With neither variable set, the default local GHif source-build path is unchanged. Use digests produced by the publish workflow for the exact GHif source SHA checked out by the consumer, and retain the workflow run and provenance evidence with the test result.

## Deploying a published digest

After the publish workflow completes, take the exact API and worker digest from its run summary. Set the image variables consumed by `compose.production.yaml`, pull both images, then start with builds disabled:

```sh
export GHIF_API_IMAGE='ghcr.io/mojtaba-arvin/ghif-api@sha256:<api-digest>'
export GHIF_WORKER_IMAGE='ghcr.io/mojtaba-arvin/ghif-worker@sha256:<worker-digest>'
docker compose -f compose.yaml -f compose.production.yaml pull api worker
docker compose -f compose.yaml -f compose.production.yaml up -d --no-build
```

The API and worker images use UID/GID 65532, a minimal scratch runtime, a CA trust bundle, a writable temporary directory and `/healthz` liveness checks. Compose overrides service health checks to use `/readyz`, so API readiness includes PostgreSQL/object storage and worker readiness includes its configured provider. The worker profile remains disabled by default and fails closed when provider configuration is incomplete. PostgreSQL and object storage remain externalizable; MinIO is the local default. Authentication and processing remain disabled unless explicitly configured.

## Upgrade and rollback

1. Record the current API/worker image digests and source revision.
2. Take a consistent PostgreSQL backup and an object-store backup/snapshot. Preserve object versions/metadata and keep both backups under the same recovery point.
3. Pull the new API/worker digests and deploy the API first. API startup applies ordered migrations; verify `/healthz`, `/readyz`, migration logs and a synthetic recording upload/validation/retrieval before enabling processing.
4. Deploy the worker only after the API and database are healthy. Observe readiness and queue state before enabling production dispatch.
5. For an application rollback, stop the worker, pin both services to the previous recorded digests, and redeploy. Do not automatically run down-migrations: schema rollback may destroy data or be incompatible with newer writes.
6. If a migration is not backward-compatible, restore PostgreSQL and object storage together to the pre-upgrade recovery point before restarting the previous binaries. Never restore only one side of the metadata/object pair.

`docker compose down` preserves named volumes. `docker compose down -v` destroys local database and object-store data and is not a production cleanup command.

The existing paired PostgreSQL/object-store restore drill is deterministic CI evidence only; it is not a measured production RPO/RTO or a substitute for testing the deployment's own backup schedule, IAM, encryption, versioning and restore permissions.

## Image verification

Inspect the multi-architecture manifest and pin its digest:

```sh
docker buildx imagetools inspect ghcr.io/mojtaba-arvin/ghif-api:main
docker buildx imagetools inspect ghcr.io/mojtaba-arvin/ghif-worker:main
```

For production, retain the workflow run URL, source commit, both image digests, SBOM/provenance attestations, database backup identifier and object-store snapshot identifier together as the deployment record.
