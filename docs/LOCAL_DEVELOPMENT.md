# Local development

Ghif uses PostgreSQL for metadata and MinIO for object bytes. Neither a cloud account nor a paid service is required for the local infrastructure. The pinned development image is a community-built MinIO image published through GHCR, not a first-party MinIO distribution; review its source and AGPL-3.0 terms before mirroring or redistributing it. Production self-hosters may configure any compatible S3 service they are licensed and authorized to operate.

## Start from a clean checkout

Requires Go 1.24+, Docker Compose and a local Docker-compatible runtime.

```sh
cp .env.example .env
docker compose up -d
set -a
. ./.env
set +a
make migrate-up
make run
```

The API also applies pending migrations at startup when `GHIF_DATABASE_URL` is configured. The explicit migration commands are:
- `make migrate-up`: apply pending migrations in ascending version order.
- `make migrate-down`: roll back only the latest applied migration. Review data-loss implications before using it.

The API listens on `GHIF_HTTP_ADDR` (default `:8080`). Verify it:

```sh
curl -i http://localhost:8080/healthz
curl -i http://localhost:8080/readyz
```

`GET /healthz` reports process liveness. `GET /readyz` checks configured dependencies: PostgreSQL is pinged and the configured MinIO bucket is checked. If neither dependency is configured, readiness reflects process readiness only. A configured dependency that cannot initialize prevents startup; a dependency that later becomes unavailable makes readiness fail.

## Authentication and device binding

Authentication is disabled by default (`GHIF_AUTH_ENABLED=false`). In this mode, the API, PostgreSQL migrations, object storage and health endpoints run, but identity/device and recording routes are not mounted.

To enable authentication, configure:
- `GHIF_DATABASE_URL`.
- Independent base64 secrets: `GHIF_AUTH_OTP_PEPPER`, `GHIF_AUTH_REFRESH_PEPPER`, and `GHIF_AUTH_ACCESS_TOKEN_PRIVATE_KEY` (32-byte Ed25519 seed or 64-byte private key).
- `GHIF_AUTH_ACCESS_TOKEN_KEY_ID`, `GHIF_AUTH_ISSUER` and `GHIF_AUTH_AUDIENCE`.
- `GHIF_OTP_PROVIDER=kavenegar`, `GHIF_KAVENEGAR_API_KEY` and `GHIF_KAVENEGAR_TEMPLATE`.

Generate independent local-only secrets with `openssl rand -base64 32`; never reuse one secret for multiple purposes or commit them. Example non-secret values: `GHIF_AUTH_ACCESS_TOKEN_KEY_ID=ed25519-local`, `GHIF_AUTH_ISSUER=ghif-local`, `GHIF_AUTH_AUDIENCE=ghif-api`.

**There is currently no runtime local/fake OTP provider.** The deterministic in-memory fake is test-only. Enabling auth requires an owner-provided Kavenegar credential and template; no credentials are supplied here and no SMS is sent by CI. If you do not want to configure a real OTP provider, leave auth disabled and understand that recording APIs will remain unavailable.

OTP/device API sequence when auth is enabled:
1. `POST /v1/auth/otp/challenges` requests a challenge.
2. The configured delivery provider sends the OTP.
3. `POST /v1/auth/otp/verify` verifies the challenge and should include `client_device_id`, `display_name` and `platform` to bind the new session to a device.
4. Use the returned bearer access token for `/v1/devices` and recording routes. Refresh via `POST /v1/auth/refresh`; logout via `POST /v1/auth/logout`.

No OTP, refresh token, signing key or provider credential should be written to logs or source control.

## Recording ingestion (Issue #18)

Recording routes are mounted only when authentication is enabled and PostgreSQL plus an S3-compatible store are configured. The recording operations are device-bound and scoped to the authenticated user and active device.

Routes on the Issue #18 implementation:
- `POST /v1/recordings/uploads`: create an upload session; requires `Idempotency-Key`.
- `PUT /v1/recordings/uploads/{sessionID}/parts/{partNumber}`: stream a bounded part with exact `Content-Length` and `X-Part-SHA256`.
- `GET /v1/recordings/uploads/{sessionID}`: inspect session and accepted parts.
- `POST /v1/recordings/uploads/{sessionID}/finalize`: finalize and verify the full object.
- `DELETE /v1/recordings/uploads/{sessionID}`: cancel an open session.
- `GET /v1/recordings` and `GET /v1/recordings/{recordingID}`: list/read owner- and device-scoped metadata.
- `GET /v1/recordings/{recordingID}/events/history`: read lifecycle audit history.
- `DELETE /v1/recordings/{recordingID}`: request asynchronous deletion.

Defaults are 512 MiB maximum recording size, 8 MiB parts, 64 parts, at most 3 open sessions per device, at most 2 concurrent part writes per session, 24-hour session lifetime, 90-day retention and a 4-hour declared-duration cap. Configure through `GHIF_RECORDING_MAX_BYTES`, `GHIF_RECORDING_PART_BYTES`, `GHIF_RECORDING_MAX_PARTS`, `GHIF_RECORDING_SESSION_TTL`, `GHIF_RECORDING_RETENTION` and `GHIF_RECORDING_MAX_DURATION`.

The server requires known Content-Length, allowlisted media declarations and matching initial container bytes. It computes part and full-recording SHA-256 while streaming and Head-verifies stored size/hash metadata before committing the uploaded state. `duration_ms` is a client-declared hint capped by configuration; Ghif does not independently parse audio to verify duration. Uploaded means durable, integrity-verified storage plus committed metadata, not processing success.

This API is internal to the Ghif backend implementation. It is not a stable Remote Vault v1 contract, and mobile clients are not required to integrate yet.

## Integration tests

The integration tests are opt-in outside CI. Provide disposable local services and set:
- `GHIF_TEST_DATABASE_URL`
- `GHIF_TEST_S3_ENDPOINT`
- `GHIF_TEST_S3_ACCESS_KEY`
- `GHIF_TEST_S3_SECRET_KEY`
- `GHIF_TEST_S3_BUCKET`

Then run:

```sh
go test -race ./...
go vet ./...
```

Tests use synthetic WAV bytes, disposable PostgreSQL state and a shared disposable MinIO bucket with random opaque object keys so the database-backed cleanup worker can process jobs across test cases. They do not call Kavenegar, paid APIs, cloud storage or VoxPipe.

## Persistent data and reset warning

Compose uses named volumes `postgres-data` and `minio-data`. `docker compose down` stops containers but preserves data. **`docker compose down -v` permanently deletes both local database and object-store volumes.** Use it only when you intentionally want to erase local development data.

## Troubleshooting

- Check service health with `docker compose ps` and logs with `docker compose logs postgres minio`.
- If the API cannot connect, confirm containers are healthy and host-side connection URLs use `localhost`, not Compose service names.
- If MinIO rejects credentials, ensure `MINIO_ROOT_USER` / `MINIO_ROOT_PASSWORD` match `GHIF_S3_ACCESS_KEY` / `GHIF_S3_SECRET_KEY` in `.env`.
- If a migration fails, inspect the first failing SQL statement and `schema_migrations`; do not delete the migration ledger manually.
- Do not expose example credentials or bind local services to public interfaces.

## Explicit gaps

- No runtime fake/development OTP delivery provider.
- No playback/download endpoint.
- No audio duration parser or independently verified duration.
- No durable processing jobs or VoxPipe adapter yet; see [Processing adapter design](design/PROCESSING_ADAPTER_DESIGN.md).
- No account deletion or user-controlled retention overrides.
- No object-store List/multipart support; cleanup inventory is PostgreSQL-backed.
