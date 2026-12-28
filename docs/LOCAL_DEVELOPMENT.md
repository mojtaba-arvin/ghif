# Local development

This guide covers the standalone GHif API and infrastructure. For the complete local recording-to-transcript experience, use the [GHif + VoxPipe product quickstart](operations/local-product-quickstart.md); it is a separate, real local E2E topology and is the recommended first-run path.

GHif's standalone local infrastructure uses PostgreSQL for metadata and MinIO for object bytes. Neither a cloud account nor a paid service is required. The pinned development MinIO image is a community-built image published through GHCR, not a first-party MinIO distribution; review its source and AGPL-3.0 terms before mirroring or redistributing it. Production self-hosters may configure an S3-compatible service they are licensed and authorized to operate.

## Start from a clean checkout

```sh
cp .env.example .env
docker compose up -d --build
docker compose ps
curl --fail http://localhost:8080/healthz
curl --fail http://localhost:8080/readyz
```

The standalone stack starts GHif API, PostgreSQL and MinIO. The API applies pending migrations at startup when PostgreSQL is configured. Go is not required for normal container startup. Authentication and processing are disabled by default, so identity/device/recording and processing routes are not mounted in this default profile.

`GET /healthz` reports process liveness. `GET /readyz` checks each configured dependency: PostgreSQL is pinged and the configured MinIO bucket is checked. A configured dependency that cannot initialize prevents startup; a dependency that later becomes unavailable makes readiness fail.

## Configuration and authentication

Copy `.env.example` only for isolated local development. Its values are examples, not secrets. Keep `.env` untracked and never reuse these values in production.

To enable authenticated local recording, configure:
- `GHIF_AUTH_ENABLED=true`
- independent 32-byte base64 `GHIF_AUTH_OTP_PEPPER` and `GHIF_AUTH_REFRESH_PEPPER`
- a 32-byte Ed25519 seed or 64-byte private key in `GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY`
- `GHIF_AUTH_ACCESS_TOKEN_KEY_ID`, `GHIF_AUTH_ISSUER` and `GHIF_AUTH_AUDIENCE`
- `GHIF_OTP_PROVIDER=kavenegar`, `GHIF_KAVENEGAR_API_KEY` and `GHIF_KAVENEGAR_TEMPLATE` for real SMS delivery.

The Kavenegar adapter is implemented, but real SMS delivery requires owner-provided credentials and a valid template and has not been verified by the local product E2E. Do not send test SMS from CI. The `local` OTP sink is reserved for the disposable product stack and requires `GHIF_RUNTIME_MODE=local` and `GHIF_LOCAL_OTP_FILE=/run/ghif-dev/otp.json`; it is rejected in production mode. If `GHIF_RUNTIME_MODE=production`, `GHIF_AUTH_JWKS_URL` must be an absolute HTTPS URL. See [identity/device design](design/IDENTITY_DEVICE_DESIGN.md) and [token security](security/IDENTITY_ACCESS_TOKENS.md).

## Recording ingestion and media

Recording routes are mounted only when authentication, PostgreSQL and S3-compatible object storage are configured. The server enforces the following defaults:
- Maximum recording: 512 MiB.
- Upload part: 8 MiB; maximum 64 parts.
- Upload-session TTL: 24 hours.
- Retention: 90 days.
- Client-declared duration cap: 4 hours (the server independently parses media metadata).

The server validates RIFF/WAVE PCM media, part and whole-object integrity, and does not accept a client-supplied object key. Upload completion is distinct from processing completion. See [recording ingestion](design/RECORDING_INGESTION_DESIGN.md), [media validation](design/MEDIA_VALIDATION_CONTRACT.md) and [media delivery](design/MEDIA_DELIVERY_CONTRACT.md).

## Optional standalone processing worker

The standalone `processing` Compose profile starts the separate GHif worker. It is intended for an operator-controlled VoxPipe deployment, not the integrated local product topology. Configure the service endpoint, OIDC token URL, client ID/secret, issuer, audience, tenant mapping and required scopes in an untracked secret source before starting it:

```sh
docker compose --profile processing up -d --build worker
```

Required environment names include `GHIF_VOXPIPE_BASE_URL`, `GHIF_VOXPIPE_OIDC_TOKEN_URL`, `GHIF_VOXPIPE_OIDC_CLIENT_ID`, `GHIF_VOXPIPE_OIDC_CLIENT_SECRET`, `GHIF_VOXPIPE_OIDC_ISSUER`, `GHIF_VOXPIPE_OIDC_AUDIENCE` and `GHIF_VOXPIPE_OIDC_TENANT_ID`. The worker fails closed if configuration or required scopes are missing. It never forwards end-user JWTs. Worker health/readiness is exposed on port 8081 in standalone Compose.

The integrated local product quickstart uses a different, local-only service-token mode between the GHif worker and local VoxPipe API. Do not copy its ephemeral credentials into a hosted deployment. The real local E2E and its recovery/isolation assertions are driven by:

```sh
python3 scripts/product_dev.py up
python3 scripts/product_dev.py e2e
python3 scripts/product_dev.py down
```

## Integration tests

Integration tests are opt-in outside CI. Use a dedicated disposable database and object bucket with `GHIF_TEST_DATABASE_URL`, `GHIF_TEST_S3_ENDPOINT`, `GHIF_TEST_S3_ACCESS_KEY`, `GHIF_TEST_S3_SECRET_KEY` and `GHIF_TEST_S3_BUCKET`, then run:

```sh
go test -p 1 -race ./...
```

Test helpers apply migrations and clear processing-owned tables. Never point these variables at development, shared or production data. Tests are serialized because they share the disposable database.

## Persistence and reset warning

Standalone Compose uses named volumes `postgres-data` and `minio-data`. `docker compose down` stops containers but preserves data. **`docker compose down -v` permanently deletes both local database and object-store volumes.** Use it only when you intentionally want to erase local development data.

## Development checks

```sh
make fmt-check
go mod verify
go test -race ./...
go vet ./...
```

See [CI validation policy](ci-validation-policy.md) for pull-request checks and [container deployment](CONTAINERS.md) for image deployment, upgrade and rollback.
