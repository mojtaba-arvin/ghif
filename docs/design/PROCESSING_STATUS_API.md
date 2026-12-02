# Processing status API

The authenticated Ghif API exposes a user/device-scoped projection of local processing state:

```http
GET /v1/recordings/{recordingID}/processing
Authorization: Bearer <ghif-access-token>
```

The access token must resolve to an active session and device that own the recording. Missing, deleted, cross-user, cross-device and revoked-device recordings return the same `404 recording not found` response.

## Response

The response is a bounded local projection, not a VoxPipe response:

```json
{
  "recording_id": "11111111-1111-4111-8111-111111111111",
  "state": "processing",
  "jobs": [
    {
      "workflow_version": "speech-v1",
      "provider": "voxpipe",
      "state": "processing",
      "attempts": 1,
      "max_attempts": 5,
      "created_at": "2026-12-03T00:00:00Z",
      "updated_at": "2026-12-03T00:01:00Z"
    }
  ]
}
```

When a recording has no processing job, `state` is `not_enqueued` and `jobs` is an empty array. When multiple workflow versions exist, `jobs` is ordered newest first and the top-level `state` reflects the newest job.

Stable job states are `queued`, `dispatching`, `processing`, `retryable_failure`, `terminal_failure`, `succeeded` and `cancelled`. The response may include a sanitized `last_error_code`, attempts and timestamps.

The API intentionally omits provider session/job IDs, idempotency keys, storage references, object URLs, tenant IDs and credentials. Responses use `Cache-Control: no-store`.

This endpoint reports only Ghif's durable orchestration state. It does not expose transcript text or claim that a succeeded provider job has a locally persisted result. A deterministic tenant-scoped result retrieval contract is tracked separately in [Issue #67](https://github.com/mojtaba-arvin/ghif/issues/67).
