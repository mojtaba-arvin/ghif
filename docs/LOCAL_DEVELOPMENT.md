# Local development

Ghif's local infrastructure is PostgreSQL for metadata and MinIO for object bytes. Neither a cloud account nor a paid service is required. The pinned development image is a community-built MinIO image published through GHCR, not a first-party MinIO distribution; the upstream community server is no longer distributed as a public prebuilt image. Review the image source and AGPL-3.0 terms before mirroring or redistributing it. Production self-hosters may configure any compatible S3 service they are licensed and authorized to operate.

## Start from a clean checkout

```sh
cp .env.example .env
docker compose up -d
```

The default Compose stack builds and runs the API from the repository's production image target; operators do not need Go installed. The API waits for PostgreSQL and MinIO health, applies pending migrations at startup, and listens on `http://localhost:8080`.

```sh
docker compose ps
curl --fail http://localhost:8080/healthz
curl --fail http://localhost:8080/readyz
```

For controlled deploys and diagnostics, the explicit host-side migration command remains available to contributors who have Go installed:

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

Then run `go test -p 1 -race ./...`. The database URL must point to a dedicated disposable test database: integration helpers apply migrations and clear processing-owned tables (including dependent result/provider-reference rows) to isolate queue tests. Do not point `GHIF_TEST_DATABASE_URL` at a development, shared or production database. Tests are serialized because they share this disposable database. Object-store tests write and delete uniquely named fixture objects/buckets.

## Persistent data and reset warning

Compose uses named volumes `postgres-data` and `minio-data`. `docker compose down` stops containers but preserves data. **`docker compose down -v` permanently deletes both local database and object-store volumes.** Use it only when you intentionally want to erase local development data.

## Troubleshooting

- Check service health with `docker compose ps` and logs with `docker compose logs postgres minio`.
- If the API cannot connect, confirm the containers are healthy and that the host-side connection URL uses `localhost`, not the Compose service name.
- If MinIO rejects credentials, ensure `MINIO_ROOT_USER` / `MINIO_ROOT_PASSWORD` match `GHIF_S3_ACCESS_KEY` / `GHIF_S3_SECRET_KEY` in your local `.env`.
- If a migration fails, inspect the first failing SQL statement and `schema_migrations`; do not delete the migration ledger manually.
- Do not expose the example credentials or bind the local services to public interfaces.


## Identity and OTP

Identity endpoints are disabled by default (`GHIF_AUTH_ENABLED=false`). Optional mobile telemetry ingestion and operator KPI reporting are disabled by default. Enabling `GHIF_MOBILE_TELEMETRY_ENABLED=true` requires authenticated device sessions and a separate 32-byte `GHIF_TELEMETRY_OPERATOR_KEY` encoded as unpadded base64url. The operator key is never a mobile-user JWT and must not be reused for OTP, refresh, cursor or deletion-receipt keys. When enabled, clients POST bounded batches to `/v1/telemetry/events`; raw events expire after 90 days and are purged immediately as part of account deletion. Telemetry remains optional and does not gate recording or upload.

Identity endpoints are disabled by default (`GHIF_AUTH_ENABLED=false`). To enable them, the deployment owner must provide:
- PostgreSQL connection configuration.
- Three base64 secrets: OTP verifier pepper, refresh-token pepper and an Ed25519 private-key seed (or 64-byte private key).
- An access-token key ID, issuer and audience.
- `GHIF_OTP_PROVIDER=kavenegar`, plus the owner's Kavenegar API key and verification template.

Generate independent local-only secrets with `openssl rand -base64 32`; do not reuse the same value for OTP, refresh tokens and the Ed25519 seed. Generate the dedicated telemetry operator key with `python3 -c 'import base64,secrets; print(base64.urlsafe_b64encode(secrets.token_bytes(32)).rstrip(b"=").decode())'`; store it only in the deployment secret manager. Example non-secret settings are `GHIF_AUTH_ACCESS_TOKEN_KEY_ID=ed25519-local`, `GHIF_AUTH_ISSUER=ghif-local` and `GHIF_AUTH_AUDIENCE=ghif-api`. Set `GHIF_AUTH_ENABLED=true` only after all required values are supplied through the deployment environment or secret manager.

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
- Optional `GHIF_VOXPIPE_OIDC_SCOPE` (must remain exactly `ingestion:read ingestion:write transcript:result:read`)

The worker fails closed if processing is enabled without PostgreSQL, object storage, an absolute secure token endpoint, the configured tenant mapping or the exact ingestion and transcript-result scopes. No Ghif end-user JWT is forwarded. Keep the provider client secret out of Git and logs.

Start only the worker profile:

```sh
docker compose --profile processing up worker
```

The profile builds and starts the separate non-root worker image from the same pinned Go toolchain/source revision; it does not mount the source tree. The API and database/object-store services remain independently operable. The worker's liveness and readiness endpoints are available at `http://localhost:8081/healthz` and `http://localhost:8081/readyz`. Readiness requires PostgreSQL, the configured object bucket and the VoxPipe service endpoint to be reachable.

Processing remains disabled in normal `docker compose up`. Do not enable the profile until an operator has supplied and verified real service credentials and the tenant mapping. CI uses fake providers and disposable storage; it does not prove a live VoxPipe deployment or transcription quality. The authenticated result API and transcript persistence remain separate Issue #45 acceptance work. See docs/design/PROCESSING_WORKER_IMPLEMENTATION.md for the worker/provider boundary.


## Production-style container images (Issue #71)

`Dockerfile` provides separate `api` and `worker` build targets from the same Go 1.24.0 toolchain. Both runtime targets use `scratch`, include only the static binary and CA trust bundle, and run as UID/GID 65532. The healthcheck helper probes the service's local `/healthz` endpoint. `.dockerignore` excludes environment files, private keys, recordings, local databases, backups and generated data from the build context.

Default local deployment:

```sh
cp .env.example .env
docker compose up -d --build
curl --fail http://localhost:8080/healthz
curl --fail http://localhost:8080/readyz
```

The API, PostgreSQL and MinIO run as containers. Authentication and processing remain disabled by default; health/readiness and infrastructure are available without paid services. To run the worker, supply the operator-owned VoxPipe client configuration in the untracked `.env` and explicitly select the `processing` profile. The worker image is separate and contains no source bind mount.

CI builds both targets, verifies their non-root image configuration, validates Compose, starts the disposable API/PostgreSQL/MinIO stack and checks API health/readiness. Main-branch container publication is configured in `.github/workflows/publish-containers.yml`: it publishes API and worker OCI images to GHCR with multi-architecture manifests, full-source-SHA tags, SBOM, provenance and GitHub attestations. No product SemVer release or GitHub Release is currently declared; deployments must pin the verified OCI digest. See [RELEASE_POLICY.md](operations/RELEASE_POLICY.md).

## Disposable GHif + VoxPipe product stack (Issues #307–#310)

The product-level local stack is separate from the standalone GHif and VoxPipe Compose stacks. Check out both repositories as sibling directories:

```text
workspace/
  ghif/
  voxpipe/
```

From the GHif checkout, run:

```sh
python3 scripts/product_dev.py up
```

The command creates a private `.env.product.local` file with mode `0600`, generates independent local-only GHif signing/OTP secrets and a random VoxPipe service token, starts the two products with independent PostgreSQL databases and storage volumes, and provisions a disposable GHif test account and device through the real local OTP flow. The reserved fictitious phone number is `+12025550123`. No SMS provider, production credential, cloud account, or permanent service secret is required.

The VoxPipe tenant UUID is generated independently from the GHif account UUID. The service token is generated in memory, stored only in the ignored local environment file for the lifetime of this disposable stack, and passed to VoxPipe as a SHA-256 digest with only `ingestion:read`, `ingestion:write`, and `transcript:result:read` scopes. It is never printed. GHif local OTP writes only the six-digit challenge code to the API container's private tmpfs; it does not persist the destination or write the code to application logs.

To run the real local speech acceptance path after the stack is ready, run:

```sh
python3 scripts/product_e2e.py
```

This generates a temporary spoken WAV inside the VoxPipe workflow-worker image, uploads it through the authenticated GHif recording API, and verifies a non-empty transcript returned by GHif after the real local Faster-Whisper model processes it. The check repeats the same upload-session, part and finalize requests to verify idempotency; restarts the GHif API/worker and both VoxPipe workers before dispatch; checks one durable GHif job/outbox and one VoxPipe workflow in their separate databases; verifies another GHif owner receives 404; and confirms deletion makes the derived transcript unreadable. It uses no fake provider, hosted STT credential or permanent secret. The temporary audio file is removed and is not included in CI artifacts.

The command prints the test account and device identifiers, but never prints the OTP or any bearer token. To inspect the current local OTP challenge for a native-app login, explicitly copy the tmpfs sink from the distroless API container into a private temporary directory:

\`\`\`sh
otp_dir="$(mktemp -d)"
chmod 700 "$otp_dir"
docker compose --env-file .env.product.local -f compose.product.yaml cp ghif-api:/run/ghif-dev/otp.json "$otp_dir/otp.json"
python3 -c 'import json,os,sys; print(json.load(open(sys.argv[1], encoding="utf-8"))["code"]); os.remove(sys.argv[1]); os.rmdir(os.path.dirname(sys.argv[1]))' "$otp_dir/otp.json"
\`\`\`

This prints the one-time code only to the local terminal and removes the temporary copy. Never put it in source, issue comments, screenshots or CI artifacts.

Stop the containers while preserving disposable data and local secrets:

```sh
python3 scripts/product_dev.py down
```

Erase only this product stack's named volumes and its local secrets:

```sh
python3 scripts/product_dev.py reset
```

Do not use the standalone `docker compose down -v` commands from either repository to reset the combined product. The product Compose file uses explicitly named GHif and VoxPipe volumes so their databases, object bytes, model cache and tenant mapping remain separate. The optional Remote Vault service is not part of this quickstart.

The bootstrap fails closed unless the API is configured with `GHIF_RUNTIME_MODE=local` and `GHIF_OTP_PROVIDER=local`. Local OTP is rejected in production mode. The test account is a local development fixture, not a production identity or an external SMS integration.
