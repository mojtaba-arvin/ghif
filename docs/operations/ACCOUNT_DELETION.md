# Account deletion and privacy lifecycle

Ghif account deletion is an authenticated, idempotent request followed by durable local cleanup. A request revokes all sessions and devices in the same PostgreSQL transaction, removes outstanding OTP challenges, fences local processing work, and schedules every known recording object and upload-part object through the existing fenced recording cleanup ledger. Processing jobs that may already have reached VoxPipe are retained as provider-erasure dependencies even when the session ID has not yet been persisted.

## Request and status

The client creates a high-entropy receipt token and keeps it as a secret. The receipt is deliberately separate from the user's access token because all access/refresh sessions are revoked as soon as the deletion request commits.

```sh
RECEIPT="$(python3 -c 'import secrets; print(secrets.token_urlsafe(32))')"
curl --fail-with-body -X DELETE http://localhost:8080/v1/account \
  -H "Authorization: Bearer $GHIF_ACCESS_TOKEN" \
  -H "X-Deletion-Receipt: $RECEIPT" \
  -H "Content-Type: application/json" \
  --data '{"confirm":true}'

# This endpoint does not accept a user JWT; the unguessable receipt is its
# sole authorization credential.
curl --fail-with-body http://localhost:8080/v1/account/deletion \
  -H "X-Deletion-Receipt: $RECEIPT"
```

The receipt must be 32 random bytes encoded as unpadded base64url. Store it securely and never include it in logs, telemetry or support tickets. Repeating the DELETE with the same receipt is idempotent. A different receipt for an already-requested deletion receives a conflict.

## States and guarantees

- `local_cleanup_pending`: sessions/devices are revoked, local processing jobs are cancelled, and object deletion is being retried through the recording cleanup ledger. The account phone identity is retained only until local cleanup finishes so it cannot be re-registered while owned local data remains.
- `provider_pending`: all known local recording objects and local account identifiers have been removed/anonymized, but one or more VoxPipe ingestion references remain. The phone number is nulled and the account remains unable to authenticate. This is not deletion completion.
- `completed`: local cleanup is complete and there are no pending provider references.

The status response reports only aggregate counts: local recordings remaining, pending storage cleanup and provider erasure references. A provider reference may temporarily be keyed by the Ghif processing-job ID while a create request is in flight or its response was lost; the job retains the stable idempotency key needed to reconcile that unknown outcome. It does not expose phone numbers, recording IDs, object keys, provider tokens or raw transcript/audio content.

## Provider boundary

The current VoxPipe Consumer API can cancel only non-terminal ingestions. It cannot erase completed source assets, transcript revisions, indexes or derived artifacts. Ghif records known session references and in-flight job references in `account_deletion_provider_refs`. The worker attaches a late-returned session ID to its pre-created deletion reference. It checks the dispatch lease before upload and while streaming (at bounded 256 KiB intervals); once it observes a deletion fence it stops reading/sending further media, skips finalization and best-effort cancels the provider session. A chunk already in flight may have reached the provider before the next check, so this is not provider-side erasure proof. Unknown create outcomes remain pending and can be reconciled using the original stable idempotency key. Ghif remains in `provider_pending` rather than claiming success. Complete provider erasure and retention exceptions require the public tenant-scoped lifecycle contract tracked by Ghif #68 / VoxPipe #304. Do not treat cancellation as erasure.

## Operator recovery

The existing recording cleanup worker retries storage deletion with a fenced lease and verifies object absence before marking a recording deleted. Inspect `recording_cleanup_jobs.last_error_code` and object-store connectivity when local cleanup remains pending. Do not manually mark jobs succeeded or force the account state to completed. Provider-pending accounts remain blocked until the provider contract is implemented and its erasure status can be reconciled.

No audio, transcript, OTP, access token, refresh token or phone number is copied into the deletion ledger.
