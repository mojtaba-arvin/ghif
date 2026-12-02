# Remote Vault Contract v1 — provisional draft

**Status: NOT STABLE / NOT IMPLEMENTED.** This note is a design aid inside Ghif. The normative contract must be moved to a separately versioned public specification repository before Android/iOS clients or Ghif claim v1 compatibility. See [Ghif issue #2](https://github.com/mojtaba-arvin/ghif/issues/2).

## Design goals

- Provider-neutral: clients depend on the contract, not Ghif URLs, Go packages, SQL schema or object-store implementation.
- Offline-first: local recording and playback work without login or network.
- Safe retries: idempotency, resumability and explicit commit states.
- Integrity: SHA-256 and server-side verification.
- Privacy: explicit opt-in, minimum metadata, no sensitive data in logs.
- Versioned: additive compatible changes, explicit deprecation and machine-readable errors.

## Provisional resources

- Identity/session: OTP challenge, verification, refresh and revocation.
- Device: register, list, rename, revoke.
- Recording: create metadata, inspect lifecycle, list and delete.
- Upload session: create, query progress, upload parts/chunks, finalize, abort.
- Processing: submit a recording revision, query job status and retrieve derived outputs (separate from storage contract where possible).

Exact paths and schemas are intentionally provisional until the standalone OpenAPI review.

## Required invariants

1. Each mutating request has an authenticated owner/device context.
2. Upload creation and chunk/finalize requests accept an idempotency key scoped to the owner and operation.
3. Server confirms committed bytes/parts; client never assumes success from a timeout.
4. SHA-256 is computed/verified by the server over the final object, not trusted from a client claim.
5. Recording states distinguish local-only, upload-pending, uploading, uploaded/verified, processing, ready, failed and deletion-pending/deleted.
6. Client retains local originals until the server confirms the final object and the user's retention policy authorizes local deletion.
7. Delete is idempotent and reports the durable lifecycle state; retries do not resurrect deleted objects.
8. Errors use stable machine-readable codes and safe retryability hints.
9. API version compatibility is explicit; unknown enum values and additive fields have documented client behavior.
10. No raw audio, transcript content, phone numbers, OTPs, access tokens or signed URLs are emitted to ordinary logs.

## Conformance deliverables

- Normative specification and OpenAPI 3.x.
- Language-neutral request/response/error fixtures.
- State-transition and idempotency test vectors.
- Mock server.
- Kotlin, Swift and Go conformance tests.
- Compatibility and deprecation policy.
- Security/privacy review and explicit license decision.

## Ownership

Android/iOS own optional clients. Ghif owns the server implementation. VoxPipe owns speech processing and is not part of the Remote Vault contract itself.
