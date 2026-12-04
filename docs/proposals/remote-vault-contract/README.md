# Remote Vault Contract proposal

**Status: draft only — not a published API and not a compatibility promise.**

This package is being prepared in Ghif only as a review artifact for Issue #2. It is not the standalone contract repository, and neither Android, iOS nor Ghif should claim v1 conformance from this draft.

## Proposed repository decisions (owner approval required)

- Proposed repository name: `remote-vault-contract` (not created).
- License: **not selected**. MIT and Apache-2.0 are candidates; no license file is supplied pending explicit owner approval.
- Contract identifier: `remote-vault`.
- First contract version: `1.0.0-draft.1`.
- API base path: `/v1` relative to the optional Ghif mount prefix `/remote-vault`.

## Contents

- [Normative draft](spec/v1.md)
- [OpenAPI draft](openapi/v1.yaml)
- [Language-neutral fixtures](fixtures/)
- [Conformance cases](conformance/CASES.md)

## Ghif opt-in mount

Ghif keeps its existing self-hosted `/v1` routes unchanged. The draft adapter is mounted separately at `/remote-vault/v1` only when `GHIF_REMOTE_VAULT_API_ENABLED=true`; the flag defaults to `false` and requires `GHIF_AUTH_ENABLED=true` plus the existing owner-supplied identity configuration. Contract clients should use the Ghif base URL ending in `/remote-vault`, so their normative `/v1/...` paths resolve without colliding with Ghif's core API.

The current implementation slices expose the session projection and a read-only device-list projection. The flag must remain disabled in default Compose and production configurations until the full public conformance suite passes.

## Device write projection

The optional adapter exposes these device operations under `/remote-vault/v1`:

- `GET /devices`: list only devices owned by the authenticated subject, including their revoked state.
- `POST /devices`: require `Idempotency-Key` (16–128 characters). The key is scoped to the authenticated subject and `device.create` operation. The first creation returns `201`; a replay returns the same device with `200`; reusing the key with a different normalized request returns `409 IDEMPOTENCY_CONFLICT`.
- `DELETE /devices/{device_id}`: revoke the subject-owned device and its bound sessions. Repeated revocation remains `204`; unknown or cross-subject IDs return `404 NOT_FOUND`.

The idempotency ledger stores keyed hashes and the resulting device reference in the same database transaction as registration. Raw idempotency keys are not persisted. Error responses use the contract envelope and include an opaque `request_id`. These routes do not change Ghif's core `/v1` API.

## Review boundary

The draft intentionally keeps authentication credential issuance outside the contract. The service validates a bearer credential and derives the subject from its verified claims. It also excludes Ghif database models, VoxPipe identifiers, storage keys, model outputs and mobile-specific implementation details.

Before publication, review identity/session lifecycle, resumable upload edge cases, retention/deletion, pagination, errors, compatibility and security. Then move this package unchanged into the owner-approved standalone repository and add a mock server plus Kotlin, Swift and Go conformance adapters. No public repository, stable API or license decision is made by this draft.
