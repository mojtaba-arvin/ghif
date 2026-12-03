# Remote Vault Contract proposal

**Status: draft only — not a published API and not a compatibility promise.**

This package is being prepared in Ghif only as a review artifact for Issue #2. It is not the standalone contract repository, and neither Android, iOS nor Ghif should claim v1 conformance from this draft.

## Approved repository decisions (2026-12-03)

- Standalone repository: `mojtaba-arvin/remote-vault-contract`.
- License: MIT, consistent with Ghif's existing permissive license and the user's explicit authorization to complete this work.
- Visibility: public.
- This in-repository copy remains a proposal until the standalone repository is created and this package is copied there.
- Contract identifier: `remote-vault`.
- First contract version: `1.0.0-draft.1`.
- API base path: `/v1`.

## Contents

- [Normative draft](spec/v1.md)
- [OpenAPI draft](openapi/v1.yaml)
- [Language-neutral fixtures](fixtures/)
- [Conformance cases](conformance/CASES.md)

## Review boundary

The draft intentionally keeps authentication credential issuance outside the contract. The service validates a bearer credential and derives the subject from its verified claims. It also excludes Ghif database models, VoxPipe identifiers, storage keys, model outputs and mobile-specific implementation details.

Before publication, review identity/session lifecycle, resumable upload edge cases, retention/deletion, pagination, errors, compatibility and security. Then move this package unchanged into the approved standalone repository and add a mock server plus Kotlin, Swift and Go conformance adapters. The connected GitHub actions do not expose account-level repository creation; no substitute repository or false publication claim is made.
