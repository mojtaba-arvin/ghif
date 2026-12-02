# Local development

Ghif's local infrastructure is PostgreSQL for metadata and MinIO for object bytes. Neither a cloud account nor a paid service is required. The pinned development image is a community-built MinIO image published through GHCR, not a first-party MinIO distribution; the upstream community server is no longer distributed as a public prebuilt image. Review the image source and AGPL-3.0 terms before mirroring or redistributing it. Production self-hosters may configure any compatible S3 service they are licensed and authorized to operate.

## Start from a clean checkout

```sh
cp .env.example .env
docker compose up -d
```

Wait until both services are healthy, then load the local environment and run the API:

```sh
set -a
. ./.env
set +a
make migrate-up
make run
```

The API also applies pending migrations at startup when `GHIF_DATABASE_URL` is configured. The explicit migration command is useful for controlled deploys and diagnostics:

- `make migrate-up` applies pending migrations in ascending version order.
- `make migrate-down` rolls back only the latest applied migration. Review data-loss implications before using it.

The API listens on `GHIF_HTTP_ADDR` (default `:8080`). `GET /healthz` reports process liveness. `GET /readyz` checks each configured dependency: PostgreSQL is pinged and the configured MinIO bucket is checked. If neither dependency is configured, readiness reflects process readiness only. A configured dependency that cannot initialize prevents startup; a dependency that later becomes unavailable makes readiness fail.

Verify both endpoints:

```sh
curl -i http://localhost:8080/healthz
curl -i http://localhost:8080/readyz
```

## Integration tests

The integration tests are opt-in outside CI. Provide disposable local services and set:

- `GHIF_TEST_DATABASE_URL`
- `GHIF_TEST_S3_ENDPOINT`
- `GHIF_TEST_S3_ACCESS_KEY`
- `GHIF_TEST_S3_SECRET_KEY`
- `GHIF_TEST_S3_BUCKET`

Then run `go test -race ./...`. The database test creates and drops an isolated schema. The object-store test writes and deletes a uniquely named fixture object.

## Persistent data and reset warning

Compose uses named volumes `postgres-data` and `minio-data`. `docker compose down` stops containers but preserves data. **`docker compose down -v` permanently deletes both local database and object-store volumes.** Use it only when you intentionally want to erase local development data.

## Troubleshooting

- Check service health with `docker compose ps` and logs with `docker compose logs postgres minio`.
- If the API cannot connect, confirm the containers are healthy and that the host-side connection URL uses `localhost`, not the Compose service name.
- If MinIO rejects credentials, ensure `MINIO_ROOT_USER` / `MINIO_ROOT_PASSWORD` match `GHIF_S3_ACCESS_KEY` / `GHIF_S3_SECRET_KEY` in your local `.env`.
- If a migration fails, inspect the first failing SQL statement and `schema_migrations`; do not delete the migration ledger manually.
- Do not expose the example credentials or bind the local services to public interfaces.


## Identity and OTP

Identity endpoints are disabled by default (`GHIF_AUTH_ENABLED=false`). To enable them, the deployment owner must provide:
- PostgreSQL connection configuration.
- Three base64 secrets: OTP verifier pepper, refresh-token pepper and an Ed25519 private-key seed (or 64-byte private key).
- An access-token key ID, issuer and audience.
- `GHIF_OTP_PROVIDER=kavenegar`, plus the owner's Kavenegar API key and verification template.

Generate independent local-only secrets with `openssl rand -base64 32`; do not reuse the same value for OTP, refresh tokens and the Ed25519 seed. Example non-secret settings are `GHIF_AUTH_ACCESS_TOKEN_KEY_ID=ed25519-local`, `GHIF_AUTH_ISSUER=ghif-local` and `GHIF_AUTH_AUDIENCE=ghif-api`. Set `GHIF_AUTH_ENABLED=true` only after all required values are supplied through the deployment environment or secret manager.

The optional Kavenegar adapter is never called in CI. The deterministic in-memory fake delivery provider is used by tests only. If auth is disabled, no identity routes are mounted. If auth is enabled, OTP delivery requires the configured owner-provided provider; no plaintext OTP, refresh token or provider key is written to application logs or PostgreSQL.


## Recording ingestion (Issue #18 merged into main)

The recording API is mounted only when identity is enabled and PostgreSQL plus an S3-compatible store are configured. Start the local Compose services from `.env.example`, then provide owner-managed identity secrets and local MinIO credentials in your untracked `.env`. Kavenegar credentials are optional only if the owner chooses that delivery provider; CI and tests use no SMS provider or production credentials.

Recording limits are server-owned and configurable with `GHIF_RECORDING_MAX_BYTES`, `GHIF_RECORDING_PART_BYTES`, `GHIF_RECORDING_MAX_PARTS`, `GHIF_RECORDING_SESSION_TTL`, `GHIF_RECORDING_RETENTION` and `GHIF_RECORDING_MAX_DURATION`. Defaults are 512 MiB per recording, 8 MiB per part, 64 parts, 24-hour upload sessions, 90-day retention and a 4-hour declared-duration cap. The server requires known Content-Length, verifies each part and the concatenated SHA-256, and never accepts an object key from the client.

For local integration tests, set `GHIF_TEST_DATABASE_URL`, `GHIF_TEST_S3_ENDPOINT`, `GHIF_TEST_S3_ACCESS_KEY`, `GHIF_TEST_S3_SECRET_KEY` and `GHIF_TEST_S3_BUCKET` to the disposable Compose PostgreSQL/MinIO services. Tests use synthetic WAV bytes, a shared disposable MinIO bucket and random object keys; they do not contact production cloud services or send SMS. The recording endpoints remain unavailable when identity or object storage is not configured.


## Authorized media retrieval (Issue #34)

After a recording has finalized and its media validation state is `accepted`, an authenticated active user/device can retrieve the verified bytes without learning MinIO details:

```sh
curl --fail-with-body \
  -H "Authorization: Bearer $GHIF_ACCESS_TOKEN" \
  http://localhost:8080/v1/recording-media/$RECORDING_ID \
  -o recording.wav

curl --fail-with-body \
  -H "Authorization: Bearer $GHIF_ACCESS_TOKEN" \
  http://localhost:8080/v1/recording-downloads/$RECORDING_ID \
  -o recording.wav
```

These routes are independent of processing and VoxPipe. Byte ranges are not implemented; Range requests receive the complete response. Missing or integrity-invalid objects fail closed. See [media delivery contract](design/MEDIA_DELIVERY_CONTRACT.md).


## Media validation (Issue #35)

The initial accepted-media set is RIFF/WAVE PCM only. The server parses container/codec metadata and actual duration independently; client MIME and duration remain untrusted hints. Unsupported, malformed, truncated or over-limit assets are rejected and cannot be enqueued for processing. There is no transcoding or speech-model execution.

## Processing worker (Issue #45)

Processing remains optional and disabled by default in the API. Recording finalization creates a durable job only after server-side WAV validation and verified storage checks; upload success still does not mean processing has completed.

The separate `ghif-worker` process is available through an opt-in Compose profile. To use it, add the deployment owner's real VoxPipe service-client configuration to the untracked `.env` file:

- `GHIF_VOXPIPE_BASE_URL`
- `GHIF_VOXPIPE_OIDC_TOKEN_URL`
- `GHIF_VOXPIPE_OIDC_CLIENT_ID` and `GHIF_VOXPIPE_OIDC_CLIENT_SECRET`
- `GHIF_VOXPIPE_OIDC_ISSUER`, `GHIF_VOXPIPE_OIDC_AUDIENCE` and `GHIF_VOXPIPE_OIDC_TENANT_ID`
- Optional `GHIF_VOXPIPE_OIDC_SCOPE` (must remain exactly `ingestion:read ingestion:write`)

The worker fails closed if processing is enabled without PostgreSQL, object storage, an absolute secure token endpoint, the configured tenant mapping or the exact ingestion-only scopes. No Ghif end-user JWT is forwarded. Keep the provider client secret out of Git and logs.

Start only the worker profile:

```sh
docker compose --profile processing up worker
```

The profile starts the worker with a local Go 1.24 toolchain container and the repository mounted read-only-by-convention for development; it does not publish a production image. The API and database/object-store services remain independently operable. The worker's liveness and readiness endpoints are available at `http://localhost:8081/healthz` and `http://localhost:8081/readyz`. Readiness requires PostgreSQL, the configured object bucket and the VoxPipe service endpoint to be reachable.

Processing remains disabled in normal `docker compose up`. Do not enable the profile until an operator has supplied and verified real service credentials and the tenant mapping. CI uses fake providers and disposable storage; it does not prove a live VoxPipe deployment or transcription quality. The authenticated result API and transcript persistence remain separate Issue #45 acceptance work. See docs/design/PROCESSING_WORKER_IMPLEMENTATION.md for the worker/provider boundary.
