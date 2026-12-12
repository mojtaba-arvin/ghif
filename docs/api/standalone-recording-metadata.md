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


## Remote Vault pagination cursor security

Remote Vault recording-list cursors are AES-256-GCM authenticated and encrypted. The token carries a version and key ID; the encrypted payload binds the authenticated subject, page size/query filter, stable keyset position, issue time and a 15-minute expiry. The key ID is authenticated as AEAD associated data. Invalid, tampered, expired, unknown-key, cross-subject and cross-filter cursors fail with the standard sanitized invalid-request response.

Configure the API with owner-generated values:

- `GHIF_REMOTE_VAULT_CURSOR_KEYS`: semicolon-separated `key-id:base64-key` entries. Each key must decode to exactly 32 random bytes; up to four keys are accepted during rotation.
- `GHIF_REMOTE_VAULT_CURSOR_ACTIVE_KEY_ID`: key ID used to issue new cursors.

During rotation, deploy the new key as active while retaining the previous key in the keyring for at least the maximum cursor TTL (15 minutes) plus deployment overlap. Remove the old key only after that window. Never reuse auth, refresh-token, tombstone-signing or provider keys for cursor encryption. The Remote Vault API remains disabled by default; enabling it without a valid cursor keyring fails startup.

Identical cursor retries under the same subject and filter are intentionally idempotent to support recovery from a lost HTTP response. A cursor cannot be replayed across subjects or query filters. This is distinct from a one-time nonce; one-time consumption would break safe retry after network loss.


Cursor hardening validation is tracked in Ghif PR #150. The PR's exact-head tests cover authenticated ciphertext tampering, subject and page-size binding, 15-minute expiry, old-key overlap during rotation, and idempotent same-scope retry. The keyring must be configured by the operator; no default or committed key is provided.


## Upload request resource bounds

Upload-part bodies are streamed from the HTTP request into MinIO with an incremental SHA-256 reader; the handler does not buffer a complete part in memory. The body is capped at the exact expected part size with `http.MaxBytesReader`, and the HTTP server enforces a five-minute total request-read deadline (in addition to the five-second header deadline). A body-read timeout returns `408 REQUEST_TIMEOUT`; the part is marked failed and a durable cleanup job is scheduled so a partial staging object cannot be acknowledged or leak indefinitely. Clients may retry the same part with the same bytes while the upload session remains open.

The five-minute bound applies to the complete request body, not a minimum throughput guarantee. Deployments should size part limits and client retry behavior for their network conditions; no production bandwidth or memory benchmark is implied by the timeout configuration.

## Authenticated media download and restore

The Remote Vault adapter exposes `GET /v1/recordings/{recording_id}/content` behind the existing bearer-authenticated route. It returns media bytes only when the authenticated subject and device own an uploaded, available recording. Missing/revoked bearer tokens are rejected by authentication before object-store access; another subject receives `404 NOT_FOUND`; a recording that is not available or has entered deletion receives `409 STATE_CONFLICT`.

The adapter never redirects and never returns a public MinIO/S3 URL. Before sending bytes it checks the stored object size and SHA-256 metadata, reads the object into a permission-restricted temporary file, verifies the full byte count and SHA-256 against PostgreSQL, and then serves the requested representation. The temporary file is removed after the response.

- Full response: `200`, `application/octet-stream`, exact `Content-Length`, strong SHA-256 `ETag`, and RFC 9530 `Content-Digest`.
- One satisfiable byte range: `206`, exact `Content-Range`, range-specific `Content-Length` and `Content-Digest`, while retaining the strong full-object ETag.
- Matching `If-Range`: honors Range; stale `If-Range`: ignores Range and returns the full `200` representation.
- Multiple, malformed or unsatisfiable ranges: `416 RANGE_NOT_SATISFIABLE` with `Content-Range: bytes */<total>`.
- A valid range larger than 8 MiB: `413 SIZE_LIMIT`; no partial bytes.
- Responses use `Cache-Control: private, no-store` and `Accept-Ranges: bytes`.

Account deletion revokes the user's sessions before cleanup begins. Backup retention or legal hold never restores download permission; the deleted account remains inaccessible even while the deletion receipt reports `backup_retention_pending` or `retention_exception`.
