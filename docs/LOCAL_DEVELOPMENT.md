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
