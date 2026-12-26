# Remote Vault v1 conformance cases — draft

A conforming implementation MUST pass these cases for every supported language adapter. Test inputs use synthetic identifiers and byte strings only.

| ID | Scenario | Expected invariant |
|---|---|---|
| AUTH-001 | Missing bearer token | 401 `UNAUTHENTICATED`; no resource lookup |
| AUTH-002 | Caller supplies another subject ID | Server ignores it; subject comes only from verified credential |
| AUTH-003 | Cross-user recording/device/upload ID | 404 `NOT_FOUND`, no existence disclosure |
| DEV-001 | Register same client device ID twice | Same logical device; no duplicate |
| DEV-002 | Revoke device | Device and all bound sessions become unusable |
| IDEM-001 | Replay create request with same key and same body | Same resource and stable response semantics |
| IDEM-002 | Replay create request with same key and changed body | 409 `IDEMPOTENCY_CONFLICT` |\n| ERR-001 | Idempotency conflict error envelope | 409 `IDEMPOTENCY_CONFLICT`, `retryable=false`, non-empty opaque `error.request_id`; when `X-Request-Id` is present it equals `error.request_id` (GHIF compatibility requires the header) |
| UP-001 | Upload valid first and final parts | Durable receipts contain exact lengths and SHA-256 values |
| UP-002 | Repeat identical part PUT | Idempotent success; no duplicate object |
| UP-003 | Repeat part number with different bytes | 409 `PART_CONFLICT` |
| UP-004 | Wrong Content-Range or total size | 400 `INVALID_REQUEST` |
| UP-005 | Wrong part Digest | 422 `INTEGRITY_MISMATCH`; part not accepted |
| UP-006 | Omit a part then finalize | Finalization remains incomplete; recording not available |
| UP-007 | Full-object digest differs from declared digest | 422 `INTEGRITY_MISMATCH`; recording not available |
| UP-008 | Timeout after durable part write | GET upload reports the part; client does not need to guess |
| UP-009 | Expired upload session | No further parts/finalization; cleanup is durably scheduled |
| PAGE-001 | Page through a stable recording collection | No duplicates or omissions while cursor remains valid |
| PAGE-002 | Reuse cursor under another subject | Cursor rejected or yields only that subject's records; no cross-user data |
| DEL-001 | Delete recording | 202 and state `deletion_pending` until object absence is verified |
| DEL-002 | Retry deletion request | Same deletion operation; no duplicate cleanup |
| DEL-003 | Cleanup worker crashes after object deletion | Retry is safe; absence is verified before `deleted` |
| DEL-004 | External provider copy remains | Deletion stays pending or returns explicit retention exception |
| COMP-001 | Unknown optional response field | Client ignores it |
| COMP-002 | Unsupported major version | Client fails closed with a clear compatibility error |
| SIZE-001 | Oversized request or part | 413 before unbounded buffering |

Each test MUST assert status, stable error code, ownership behavior and idempotency. Tests MUST NOT depend on a specific database schema, object-store product, mobile framework or cloud provider.

| SESS-001 | Read current session | Returns only the current subject's session projection |
| SESS-002 | Revoke current session | Current bearer token becomes unusable immediately |
| ACCDEL-001 | Request account deletion | Sessions/devices are revoked before local cleanup begins |
| ACCDEL-002 | Poll after session revocation | High-entropy deletion receipt authorizes status without a user JWT |
| ACCDEL-003 | Provider erasure is outstanding | State remains `provider_pending`; no false completion |
| ACCDEL-004 | Repeat same idempotency key and receipt | Same deletion operation is returned |
| ACCDEL-005 | Use a different receipt for an existing operation | 409 conflict; no second deletion operation |
