# Push delivery lifecycle

This document defines the server-side boundary after a device has registered an APNs or FCM token. Registration, submission and delivery are separate facts.

## State model

| State | Meaning |
|---|---|
| `queued` | A durable delivery request is waiting for a worker. |
| `submitted` | A worker owns the leased attempt and is contacting the provider. |
| `provider_accepted` | APNs/FCM accepted the submission and returned a provider message identifier. This is not device delivery. |
| `delivered` | An authenticated, provider-verified delivery receipt confirms delivery. |
| `retryable_failure` | The attempt failed transiently or timed out with an ambiguous provider outcome. Retry uses the same delivery idempotency key. |
| `permanent_failure` | The provider rejected the request for a non-retryable reason. |
| `unregistered` | The provider or token store confirmed that this device token is no longer registered; only that device's registration is revoked. |
| `unknown` | The provider outcome cannot be established safely. Do not report delivery. |

A successful APNs/FCM HTTP response is only `provider_accepted`. The service must not manufacture a `delivered` state from a message ID, a successful API call, client permission telemetry, or a send attempt. APNs/FCM deployments without an authoritative per-message delivery receipt will remain at `provider_accepted` or `unknown`.

## Idempotency and retry

- Each delivery has a stable delivery ID and idempotency key.
- A timeout after provider acceptance is ambiguous. Retry with the same logical delivery idempotency key; never create a new logical delivery to hide an unknown outcome.
- The key is an internal deduplication/correlation boundary. APNs/FCM do not provide a universal exactly-once send guarantee; adapters must not claim one, and duplicate device notifications remain possible after an ambiguous timeout unless the specific provider path offers verified deduplication.
- Receipt event IDs are unique per provider. Replaying the same event and payload digest is a no-op; reusing an event ID with different content is a conflict.
- Retryable failures use bounded exponential backoff. Permanent failures are terminal.

## Privacy and ownership

- The authenticated account/device owns the registration and delivery. A client cannot nominate another account or installation.
- Notification payloads contain only an allowlisted category and an opaque resource reference. They do not contain user-generated text, phone numbers, contacts, recording content, media bytes or provider credentials.
- Raw APNs/FCM tokens and provider credentials are never logged or returned by delivery APIs.
- Provider-accepted message identifiers are opaque metadata; raw provider payloads are not stored in receipt records.
- A synchronous provider invalid-token response revokes only the registration whose keyed token hash matches the exact token sent. A delayed receipt may update the delivery state, but it never revokes a possibly rotated registration.
- Push delivery remains optional. Failures cannot block authentication, recording, upload, processing, deletion, or offline operation.

## Implementation boundary

The provider-neutral worker, PostgreSQL outbox/receipt repository and APNs/FCM adapter ports in `internal/pushdelivery` are the deterministic execution contract. `internal/pushtokens` exposes an internal token source that decrypts only an active registration and compares the keyed token hash before revocation. Production credential custody and provider-specific network clients remain operator-managed. A provider adapter may emit `delivered` only through a receipt verifier that authenticates the provider event; absent that capability, it must not claim delivery.
