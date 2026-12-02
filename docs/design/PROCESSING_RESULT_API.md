# Processing result API

The authenticated Ghif API exposes the immutable transcript result only after the worker has fetched every VoxPipe result page, validated source provenance and persisted the complete result in the same transaction that marks the job succeeded.

```http
GET /v1/recordings/{recordingID}/processing/result
Authorization: Bearer <ghif-access-token>
```

The request is scoped to the authenticated user and active device. Cross-user, cross-device, revoked-device, deletion-pending and deleted recordings return the same 404 response. A successful read is recorded in `processing_result_access_events`. Responses use `Cache-Control: no-store` and an ETag derived from the canonical stored-result SHA-256.

## States

- `not_enqueued`: no durable processing job exists yet (202).
- `pending`: queued, dispatching, processing or retryable work remains (202).
- `failed`: provider processing ended in a terminal failure (200, with a sanitized stable error code).
- `cancelled`: processing was cancelled (200).
- `completed`: a complete immutable transcript result is durably stored (200).

A provider ingestion status of `completed` is not sufficient to mark a Ghif job succeeded. The worker must fetch `GET /v1/ingestions/{session_id}/result` with the dedicated VoxPipe `transcript:result:read` scope, pin the returned transcript ID/revision, retrieve all pages, validate the complete result, reopen and fully verify the original media bytes, and compare the source SHA-256. Only then does one PostgreSQL transaction insert the immutable result, update the processing job to `succeeded`, and complete the outbox entry.

The stored result contains schema version, transcript ID/revision, VoxPipe asset ID, language, full transcript text, provider/model provenance, source audio digest, generation time, speakers, timed segments and word timings. It excludes tenant IDs, provider session IDs, storage references, credentials and provider-internal error payloads.

## Persistence and bounds

- Each VoxPipe response page is bounded to 1 MiB and at most 100 segments.
- At most 100 pages / 10,000 segments are accepted for one result.
- Each segment is bounded to 1,000 words and the speaker list to 100 entries.
- The complete canonical result is bounded to 15 MiB before persistence.
- A result hash is computed over PostgreSQL's canonical JSONB representation and verified on every read.
- Empty transcripts are valid completed results when the provider returns an immutable transcript revision with empty text and zero segments.
- Result retrieval is read-only and retry-safe. Worker crashes before commit cause a fresh fetch; crashes after commit observe a succeeded job and cannot create a second result.

Recording deletion, retention expiry and account deletion remove the stored transcript JSON. Minimal access audit events remain without the result payload. Account deletion remains `provider_pending` until the separate provider erasure contract reports completion; local result removal is not a claim that VoxPipe data was erased.
