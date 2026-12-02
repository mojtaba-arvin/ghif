# Authorized media delivery contract (Issue #34)

## Routes

- `GET /v1/recordings/{recordingID}/media` streams the validated media inline.
- `GET /v1/recordings/{recordingID}/download` streams the same bytes as an attachment.

Both routes require the existing Ghif bearer access token and a principal with an active device. The recording must belong to both the authenticated user and the authenticated device, be `uploaded`, have no deletion timestamp, and have an explicit `recording_media_validations.state='accepted'` row. Processing state and VoxPipe availability are not consulted.

## Integrity and storage boundary

Before sending any bytes, Ghif:
1. Locks the eligible recording row with `FOR SHARE`, so a concurrent deletion transition waits for the active response.
2. Checks the object-store HEAD size and SHA-256 metadata against the committed recording ledger.
3. Streams the complete object once into a SHA-256 hasher with constant memory and verifies the actual byte count and digest.
4. Opens the immutable object key again and streams exactly the committed length to the client.

This uses two sequential object reads to avoid sending corrupt bytes before verification. Ghif-generated object keys are immutable through the public API; storage credentials and object keys never enter the response. A missing object, mismatched size/hash metadata or actual byte corruption fails closed with a generic 503 response.

The database row lock is held for the duration of the response. Client cancellation closes the upstream object reader and releases the lock, allowing deletion/cleanup to proceed. Slow clients therefore hold one database connection and a shared row lock for the response lifetime; deployments should size the DB pool and ingress limits accordingly.

## HTTP behavior

- `Content-Type` comes from verified media metadata, never the client declaration.
- `Content-Length` is the committed actual size.
- Strong `ETag` is the verified SHA-256 digest.
- `Cache-Control: private, no-store`, `Vary: Authorization` and `X-Content-Type-Options: nosniff` are set.
- Byte ranges are deliberately not implemented. Range requests are ignored and receive the complete 200 response; `Accept-Ranges: none` makes this explicit.
- No redirect, presigned URL, bucket name, object key or storage credential is exposed.

The initial supported validator policy is WAV/PCM only. Other formats remain unavailable until they have an accepted validation implementation.
