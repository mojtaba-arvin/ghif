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


## Recording ingestion (issue #18 implementation branch)

The recording API is mounted only when identity is enabled and PostgreSQL plus an S3-compatible store are configured. Start the local Compose services from `.env.example`, then provide owner-managed identity secrets and local MinIO credentials in your untracked `.env`. Kavenegar credentials are optional only if the owner chooses that delivery provider; CI and tests use no SMS provider or production credentials.

Recording limits are server-owned and configurable with `GHIF_RECORDING_MAX_BYTES`, `GHIF_RECORDING_PART_BYTES`, `GHIF_RECORDING_MAX_PARTS`, `GHIF_RECORDING_SESSION_TTL`, `GHIF_RECORDING_RETENTION` and `GHIF_RECORDING_MAX_DURATION`. Defaults are 512 MiB per recording, 8 MiB per part, 64 parts, 24-hour upload sessions, 90-day retention and a 4-hour declared-duration cap. The server requires known Content-Length, verifies each part and the concatenated SHA-256, and never accepts an object key from the client.

For local integration tests, set `GHIF_TEST_DATABASE_URL`, `GHIF_TEST_S3_ENDPOINT`, `GHIF_TEST_S3_ACCESS_KEY`, `GHIF_TEST_S3_SECRET_KEY` and `GHIF_TEST_S3_BUCKET` to the disposable Compose PostgreSQL/MinIO services. Tests create unique temporary MinIO buckets and synthetic WAV bytes; they do not contact cloud services or send SMS. The recording endpoints remain unavailable when identity or object storage is not configured.


## Authorized media retrieval (Issue #34)

After a recording has finalized and its media validation state is `accepted`, an authenticated active user/device can retrieve the verified bytes without learning MinIO details:

```sh
curl --fail-with-body \
  -H "Authorization: Bearer $GHIF_ACCESS_TOKEN" \
  http://localhost:8080/v1/recordings/$RECORDING_ID/media \
  -o recording.wav

curl --fail-with-body \
  -H "Authorization: Bearer $GHIF_ACCESS_TOKEN" \
  http://localhost:8080/v1/recordings/$RECORDING_ID/download \
  -o recording.wav
```

These routes are independent of processing and VoxPipe. Byte ranges are not implemented; Range requests receive the complete response. Missing or integrity-invalid objects fail closed. See [media delivery contract](design/MEDIA_DELIVERY_CONTRACT.md).
