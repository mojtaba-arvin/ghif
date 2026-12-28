# Processing worker implementation

## Current boundary

GHif's processing worker is a separate process built from the same source revision as the API. In the standalone Compose stack it is opt-in through the `processing` profile and requires an operator-managed VoxPipe OIDC service identity. In the integrated local product stack, `scripts/product_dev.py` starts the GHif worker and local VoxPipe services with disposable, tenant-scoped local credentials.

The integrated local product E2E is the supported demonstration path for the full recording-to-transcript flow:

```sh
python3 scripts/product_dev.py up
python3 scripts/product_dev.py e2e
python3 scripts/product_dev.py down
```

This exercises real local HTTP calls, PostgreSQL state, local model inference and GHif result retrieval. It does not prove a hosted VoxPipe deployment, production OIDC credentials, external-provider dispatch, provider-side erasure or production transcription quality.

## Data and trust boundaries

- GHif owns account/device authorization, original recording metadata and bytes, processing jobs/outbox, persisted transcript results and user-visible processing state.
- VoxPipe owns its independent ingestion, workflow, transcript and model-runtime data.
- GHif streams verified audio bytes to the versioned VoxPipe Consumer API; it does not pass storage object keys, signed URLs or end-user JWTs.
- Worker service credentials are separate from mobile-user credentials. Production tenant identity comes from the verified service identity/mapping, not a caller-supplied tenant ID.
- The worker fails closed when provider URL, credentials, tenant mapping or required scopes are incomplete.

## Durable processing behavior

Processing is durable and restart-aware. Jobs and outbox work are stored in PostgreSQL, claimed under leases and retried with bounded attempts/backoff. Stable idempotency keys protect dispatch and reconciliation when a network response is lost after VoxPipe has persisted a request. Lease tokens fence stale workers from mutating current job state.

The worker does not treat provider-side completion as GHif success. It retrieves the immutable, tenant-scoped result, validates source provenance and content, and persists the complete result in GHif before marking the job successful. The authenticated result endpoint is:

```http
GET /v1/recordings/{recordingID}/processing/result
Authorization: Bearer <ghif-access-token>
```

See [Processing result API](PROCESSING_RESULT_API.md), [Processing status API](PROCESSING_STATUS_API.md) and [orchestration design](PROCESSING_ORCHESTRATION_DESIGN.md).

## VoxPipe Consumer API operations

The adapter uses the versioned public VoxPipe Consumer API contract. The flow includes:
- Create ingestion with an idempotency key and expected source size/hash.
- Upload the actual audio bytes.
- Finalize and reconcile/poll the ingestion session.
- Retrieve the complete immutable transcript result using the dedicated result-read capability.
- For local recording deletion, request and verify VoxPipe local erasure with its own idempotency key and tenant-scoped receipt.

Cancellation is not data erasure. A local VoxPipe erasure receipt is not evidence that an external transcription provider erased its copy or that off-host backups expired. Keep external provider retention, backup retention and legal-hold states separate.

## Standalone worker configuration

The standalone Compose worker uses operator-managed OIDC settings:
- `GHIF_VOXPIPE_BASE_URL`
- `GHIF_VOXPIPE_OIDC_TOKEN_URL`
- `GHIF_VOXPIPE_OIDC_CLIENT_ID` and `GHIF_VOXPIPE_OIDC_CLIENT_SECRET`
- `GHIF_VOXPIPE_OIDC_ISSUER`, `GHIF_VOXPIPE_OIDC_AUDIENCE` and `GHIF_VOXPIPE_OIDC_TENANT_ID`
- `GHIF_VOXPIPE_OIDC_SCOPE` with the least-privilege permissions required by the deployed VoxPipe contract.

The default standalone stack does not start the worker. Never paste the disposable local product token or tenant mapping into production. See [container deployment](../CONTAINERS.md) and [production deployment checklist](../operations/DEPLOYMENT_GUIDE.md).

## Acceptance boundaries

The local product E2E proves a real local GHif → VoxPipe → GHif processing path on its pinned source inputs. It does not establish:
- production service identity, OIDC key custody or live hosted-provider dispatch;
- external-provider erasure or off-host backup expiry;
- measured production RPO/RTO or incident-response readiness;
- native iOS end-to-end acceptance or independent mobile security review.

Use [the roadmap](../ROADMAP.md) for current dated acceptance state. Do not describe optional or external acceptance gates as completed based only on local CI.
