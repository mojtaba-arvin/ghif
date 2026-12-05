# Standalone recording metadata

The Remote Vault draft projection can create a recording resource before any audio upload exists. It is intentionally independent of the object-store client and upload-session service.

## Availability

The projection is disabled by default. Enable it with `GHIF_REMOTE_VAULT_API_ENABLED=true` after configuring the authenticated API and database. Ghif mounts this draft projection below `/remote-vault` to keep it separate from the core recording API.

## Routes

- `POST /remote-vault/v1/recordings` creates metadata.
- `GET /remote-vault/v1/recordings` lists the authenticated subject's recordings with stable cursor pagination.
- `GET /remote-vault/v1/recordings/{recording_id}` reads a recording owned by the authenticated subject.

Creation requires a bearer session associated with a registered, active device and an `Idempotency-Key` containing 16–128 printable ASCII characters.

## Create request

The JSON body may contain:

- `recorded_at`: RFC 3339 timestamp; normalized to UTC and PostgreSQL microsecond precision.
- `duration_ms`: optional positive duration, bounded by the configured maximum recording duration.
- `content_type_hint`: optional informational media-type hint; normalized to lowercase.
- `client_reference`: optional opaque client reference, at most 128 characters.

These fields are client declarations, not verified media facts. The client reference is stored for later correlation and is not echoed in the public recording projection.

## Metadata-only state

A successful first create returns HTTP 201 and a recording in state `created`. An idempotent replay with the same normalized request returns HTTP 200 and the same recording ID. Reusing the same key with a different normalized request returns HTTP 409 (`IDEMPOTENCY_CONFLICT`).

Before an upload session is created, the response contains:

- `expected_size_bytes: null`
- `size_bytes: null`
- `sha256: null`
- `content_type: null`

The operation does not create an upload session, object-store object, placeholder size, or placeholder digest. A later upload workflow may attach an upload session to this recording resource; the existing core upload route is unchanged by metadata creation.

The projection maps the internal `uploaded` state to contract state `available`. Internal `cancelled` uploads are represented as `failed` with `error_code: UPLOAD_CANCELLED`; the public draft contract does not expose a separate cancelled state.

List cursors are opaque and subject-scoped. Recording lookups are subject-scoped; a recording owned by another user is reported as not found.

This is an opt-in draft projection, not a claim of stable-v1 or full Remote Vault conformance.
