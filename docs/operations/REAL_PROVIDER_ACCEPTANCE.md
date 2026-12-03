# Credentialed VoxPipe dispatch acceptance

Status: operator-only acceptance procedure for Ghif #91. The deterministic fake-provider Compose test is the required public CI path; this procedure is opt-in and must use an operator-controlled test tenant and synthetic audio.

## Safety boundary

- Keep `GHIF_PROCESSING_ENABLED=false` until the complete preflight has passed.
- Use a dedicated VoxPipe test tenant and a synthetic WAV fixture. Never use a user's recording for this smoke test.
- Supply all secrets through the deployment secret manager. Do not paste token values, client secrets, private keys or JWTs into a terminal transcript, issue, CI variable output or evidence artifact.
- The worker obtains a service token with client credentials. Ghif end-user access/refresh tokens are never forwarded to VoxPipe.
- A successful fake-provider test proves local orchestration only. A successful real-provider smoke test proves only the tested tenant/configuration at the recorded time; it is not a blanket production availability or provider-erasure guarantee.

## Required configuration

Set the following values in the worker's deployment environment:

| Variable | Purpose |
| --- | --- |
| `GHIF_VOXPIPE_BASE_URL` | HTTPS base URL of the intended VoxPipe service |
| `GHIF_VOXPIPE_OIDC_TOKEN_URL` | HTTPS client-credentials token endpoint (HTTP is permitted only for loopback tests) |
| `GHIF_VOXPIPE_OIDC_CLIENT_ID` | Dedicated least-privilege worker client ID |
| `GHIF_VOXPIPE_OIDC_CLIENT_SECRET` | Secret-manager supplied client credential |
| `GHIF_VOXPIPE_OIDC_ISSUER` | Exact expected token issuer |
| `GHIF_VOXPIPE_OIDC_AUDIENCE` | Exact VoxPipe API audience |
| `GHIF_VOXPIPE_OIDC_TENANT_ID` | Explicit UUID mapping for the dedicated test tenant |
| `GHIF_VOXPIPE_OIDC_SCOPE` | Exactly `ingestion:read ingestion:write transcript:result:read` |
| `GHIF_PROCESSING_ENABLED` | Set to `true` only after preflight and operator approval |

The normal deployment also requires the documented PostgreSQL, S3-compatible storage, worker concurrency, lease and timeout settings. The lease duration must exceed the VoxPipe request timeout by at least 30 seconds.

## Secret-safe preflight

1. Confirm the deployment is pointed at the intended VoxPipe base URL and token issuer. Validate DNS/TLS and the token endpoint from the worker network.
2. Confirm the client is dedicated to Ghif and is limited to the three ingestion/result scopes above. No admin, tenant-management, billing or delete scopes are permitted.
3. Confirm the configured tenant UUID is the operator-approved test tenant. Never infer it from a user ID, phone number or a client-supplied request field.
4. Start Ghif with processing disabled. Verify API health/readiness and that the worker reports disabled/not-ready without attempting provider dispatch.
5. Inspect configuration using a secret-redacting mechanism. Only report variable names and presence/absence; never print values or decode a JWT in logs.
6. Confirm the service token's issuer, audience, tenant, authorized party (when present), scope and expiry match the configured values. The worker performs claim-shape/configuration checks; VoxPipe remains responsible for cryptographic signature/JWKS verification and authorization.
7. Confirm provider readiness separately from Ghif API readiness. A provider outage must not make local recording and authenticated retrieval APIs appear healthy when their own dependencies are healthy, nor may it be reported as provider-ready.

## Opt-in smoke test

After the operator approves the preflight:

1. Enable processing for the isolated test deployment only.
2. Upload one short synthetic PCM WAV through the authenticated Ghif recording API and finalize it normally.
3. Observe the job transition through dispatch and provider processing using sanitized job IDs and state names only.
4. Retrieve the durable result through Ghif's authenticated owner/device result API.
5. Restart the worker during a second synthetic test and verify lease recovery/idempotent dispatch without duplicate result revisions.
6. Disable processing, revoke the service credential, and verify that the worker fails closed while local recording/result APIs remain independently available.
7. Reconcile any provider job/session created by the test and remove synthetic test data according to the test tenant's retention policy.

## Evidence record

Record only:

- Ghif commit SHA and VoxPipe release/commit identifier.
- Test date/time, deployment environment identifier (non-secret), and synthetic fixture checksum.
- The names of required configuration variables and whether each was present/valid (never values).
- Sanitized job correlation ID, observed state transitions, result retrieval outcome and restart/retry outcome.
- Credential revocation and test-data cleanup outcome.

Do not attach request/response bodies, JWTs, token endpoint responses, provider credentials, audio, transcript text, phone numbers, object keys or internal URLs.

## Failure handling

- Missing or invalid client credentials, issuer, audience, scope or tenant mapping: leave processing disabled and fix deployment configuration.
- Token endpoint failure or invalid token claims: fail closed; do not retry with an end-user JWT or broaden scopes.
- Provider timeout or unknown dispatch outcome: use the stable job/idempotency and reconciliation behavior; do not manually create a second job.
- Provider deletion/retention questions: follow Ghif #68 and VoxPipe #312. Local result deletion, cancellation and this smoke test are not provider erasure receipts.

Related: Ghif #45 (local Compose fake-provider E2E), Ghif #68 (provider-side erasure and retention), VoxPipe #312.


## Automated credential preflight

Before enabling processing, run the standard-library-only preflight inside the worker deployment environment:

```sh
python3 scripts/real_provider_preflight.py
```

It requests a client-credentials token over HTTPS, validates issuer, audience, tenant UUID, exact ingestion/result scopes, expiry, not-before and optional authorized-party claims without printing the token or any claim values, then probes a protected VoxPipe read endpoint. VoxPipe's API remains authoritative for JWT signature/JWKS verification and authorization; a local JWT payload decode is not signature verification.

A successful result reports only check names and `ready: true`. Missing/invalid configuration or a rejected token fails closed and reports variable names or sanitized error codes only. The script never prints the client secret, token, JWT, token response or tenant identifier. Its tests use synthetic claims and make no network or paid-provider calls.
