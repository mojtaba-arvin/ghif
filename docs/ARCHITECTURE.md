# Ghif architecture

**Status:** live implementation boundary, 2026-12-14. Protected `main` is `9568f4fa974b25bc5c6beeae5ea237640332afca` after documentation refresh PR #292; latest container publication source is `ec8f76372c730d4985865833eaadb799a7455bf6` after receipt-security PR #290. PR #290 passed exact-head policy, Go/race/integration, Compose, multi-architecture image publication and live Kotlin/Swift adapter checks; it adds cross-subject receipt ownership enforcement and concurrency coverage. Latest immutable API/worker digests and attestations are recorded in [RELEASE_POLICY.md](operations/RELEASE_POLICY.md). Stable mobile auth/device API `1.0.0` is published in PR #291; Android pin update merged in #294 and iOS pin update #285. Android/iOS telemetry senders are merged (#280/#281); stable telemetry `1.0.0` candidate is in Draft PR #295, while protected `main` remains on draft `1.0.0-draft.1`; Android lifecycle/consent and iOS exact-version conformance remain promotion gates. This is implementation and CI evidence, not production certification.

## Product and ownership boundaries

Ghif is a self-hostable Go modular monolith and product control plane. It owns:

- User identity, sessions, device registration and authorization.
- Recording metadata, upload sessions, integrity verification and object lifecycle.
- Processing-job orchestration, provider credentials/configuration and user-visible processing state.
- Persisted result revisions, provenance, access audit, retention and account-deletion orchestration.

VoxPipe is an independently deployable audio-processing engine. It owns audio processing and provider-specific processing state. Ghif calls only VoxPipe's documented, versioned Consumer API using a service identity and least-privilege scopes. Ghif does not import VoxPipe internal packages or database models, and never forwards end-user JWTs to VoxPipe.

The provisional Remote Vault document is a client-contract proposal, not a dependency of the Ghif backend and not a stable or published API.

## Deployment model

- One API process and one separately runnable processing worker, built from the same Go repository.
- PostgreSQL is the source of truth for identity, devices, recordings, jobs, processing metadata, results, audit and deletion state.
- MinIO is the local Compose object-store default. An S3-compatible endpoint can be configured; no mandatory cloud service is required.
- The default Compose profile starts the API and local dependencies. The opt-in `processing` profile adds the worker. Processing remains disabled unless an operator supplies explicit provider URL, OIDC issuer/audience, service credentials and tenant UUID mapping.
- API and worker images run as non-root. Production Compose requires immutable image digests. Multi-architecture publication, SBOM and provenance are implemented in the merged container release workflow.

Ghif is not split into microservices. Kubernetes, a mandatory hosted control plane, paid AI execution and dashboard expansion are non-goals.

## Implemented module boundaries

The current repository is organized around these logical modules:

- `identity`: OTP/session lifecycle, refresh-token rotation, authentication and account deletion.
- `recordings`: recording ownership, upload/finalization lifecycle, media validation and retention.
- `processing`: durable jobs/outbox, worker leases/retries, VoxPipe Consumer API adapter, result persistence and result authorization.
- `storage`: object-store interface and MinIO/S3-compatible implementation.
- `database`: PostgreSQL pool, migrations and transaction boundaries.
- `httpapi` and `config`: HTTP contracts, middleware, readiness and explicit runtime configuration.

These are in-process module boundaries, not independently deployed services. There is no shipped dashboard module or dashboard UI in this delivery scope.

## Recording and processing lifecycle

1. An authenticated owner/device creates an upload session. The API validates media constraints and server-side integrity; client-provided filenames, MIME types and hashes are not trusted without validation.
2. Finalization commits the verified object and recording metadata, then creates the durable processing job/outbox work. Upload completion is distinct from processing completion.
3. The worker claims a job with a lease, uses the stable idempotency key and service identity to call VoxPipe, and persists the provider session reference. Retries and lease recovery must not create duplicate logical work.
4. Provider status is not Ghif success. A job becomes successful only after Ghif has fetched and validated the complete result and durably persisted it.

### Result retrieval status

The versioned VoxPipe Consumer API for tenant-scoped transcript retrieval and Ghif's result integration are merged. Ghif persists immutable result revisions, verifies canonical hashes/provenance, exposes owner/device-scoped retrieval, and only marks processing successful after durable persistence. API/worker readiness and fail-closed processing-profile checks are also merged. Real credentialed provider dispatch remains a separate operator-controlled acceptance gate in #91.
## Security and tenant isolation

- User-facing recording, job and result reads are authorized against the authenticated user and device ownership.
- Worker-to-VoxPipe authentication uses an OIDC service principal with explicit issuer, audience, tenant UUID mapping and the minimum required scopes.
- Tenant identity is derived from verified service credentials, never from a caller-supplied tenant ID.
- End-user JWTs, provider tokens, OTPs, phone numbers, signed object URLs, audio and transcript content are not written to ordinary logs.
- A missing provider mapping or credential is a startup/configuration failure; the worker must not guess a tenant or silently fall back to another identity.

## Privacy and deletion

Merged `main` includes receipt-based account deletion, immediate session/device revocation, fenced local cleanup, legal-hold exceptions, provider-reference tracking, and the independent signed tombstone register. Accounts with unresolved provider references remain `provider_pending` or `retention_exception`; local cleanup and VoxPipe local erasure are not provider-side deletion receipts.

Restore-time privacy reconciliation is implemented: the PostgreSQL/MinIO snapshot exporter, deterministic plan, explicit apply coordinator, signed receipt ledger, current-register-head verification, and API/worker startup fence are merged. The disposable pre-deletion restore drill passed in workflow [#48817501877](https://github.com/mojtaba-arvin/ghif/actions/runs/48817501877), including partial-failure retry, repeated replay, tenant isolation, and active/released/expired hold behavior. This does not establish production RPO/RTO, off-host backup expiry, or provider-side erasure. Follow [RESTORE_RECONCILIATION.md](operations/RESTORE_RECONCILIATION.md) for every real restore.

VoxPipe provider-side erasure and retention receipts remain an external dependency tracked by Ghif #68 and VoxPipe #312/#327/#328. Never report end-to-end deletion while those receipts are absent.
## Remote Vault contract status

The optional Remote Vault contract is maintained in the separate public [remote-vault-contract](https://github.com/mojtaba-arvin/remote-vault-contract) repository. Its current main is `d343e035ced757316ab7543bd8615744d4e16d6a` and its OpenAPI remains `1.0.0-draft.7`; the tested normative contract pin for runs #49142399048 and #49142399039 is `0196238a28618921baedaaf25dca95603cdf7b7f`. The latest PR #138 refreshes evidence documentation only, not the normative API, vectors or adapter sources. Live Kotlin/Swift adapter conformance runs #49140356365 and #49142399039 passed against four disposable Ghif identities using the pinned adapter suite. PRs #276/#278 add HTTP identity authorization and JWT rejection coverage. The separate Go/race/Compose run #49142399048 passed DUR-001..015 on disposable PostgreSQL+MinIO; production storage/RPO/RTO and independent Contract #19 acceptance remain open. The Ghif-local `REMOTE_VAULT_V1_DRAFT.md` is not a substitute for that independent source of truth. Do not claim stable Android/iOS v1 compatibility.

## Mobile client contracts and branding

- `docs/contracts/MOBILE_CLIENT_API_V1.yaml` is published as stable `1.0.0` in PR #291 at immutable source commit `bd7773158754db477eca896da1f47b0eb8ffbf02`. Route-to-handler validation, deterministic Android/Swift fixtures, and HTTP coverage for OTP, refresh, session, device and account-deletion routes are merged. Android PRs #264/#271 and iOS PR #278 implement and test the client surface; Android stable fixture pin is merged in Android PR #294 and iOS package pin update is pending PR #285. No production SMS activation is implied.
- `docs/contracts/MOBILE_TELEMETRY_V1.yaml` and `MOBILE_TELEMETRY_EVENT_V1.schema.json` define the five-event stable-v1 candidate `1.0.0` in Draft PR #295; protected `main` remains at `1.0.0-draft.1` until merge and Android lifecycle/consent plus iOS exact-version consumer conformance pass. Authenticated device-bound ingestion, idempotency, rate limits, 90-day raw-event retention and account-deletion purge are covered by PR #253. PR #261 adds 400-day account-linked KPI contributions, 90-day operation-correlation retention, an operator-key-protected aggregate API, client-observed activation/activity/recording/retention metrics, and server upload success from `upload_sessions`; account deletion purges the linked contribution state. PR #264 injects an unavailable telemetry ingester and verifies a 503 response while authenticated recording upload-session creation succeeds. Android's bounded account-linked queue/batch sender is merged in Android PR #280; iOS's authenticated batch sender is merged in iOS PR #281. Both remain optional/manual and do not gate recording/import. PR #295 is rebuilt from current `main`; the superseded stacked PR #273 remains Draft pending closure after replacement acceptance. Store installs and APNs/FCM delivery remain omitted until their authoritative external sources are configured.
- `ghif.brand-profile/v1` schema, immutable ZIP-byte SHA-256 semantics, same-commit asset pinning, safe archive validation and synthetic readiness tests are merged. Android consumes the full profile/archive in PR #268 with synthetic CI evidence. iOS currently links the canonical profile documentation and has separate Ghif build configuration, but the inspected iOS main does not yet contain equivalent profile/archive ingestion and verification. #208 remains open for that consumer gap and for owner-approved production identifiers, palette, display name, logo/icon assets and real archives. No production values are fabricated.
- Identity, telemetry, push and Remote Vault remain independently optional. None may gate offline/local recording, playback, export or deletion.

## Operational evidence and limitations

- API and worker images are published to GHCR as multi-architecture `linux/amd64` and `linux/arm64` manifests. The workflow attaches BuildKit SBOM/provenance and GitHub build-provenance attestations.
- Latest `main` publication after receipt-binding PR #290 uses source `ec8f76372c730d4985865833eaadb799a7455bf6` and passed in run [#49269453690](https://github.com/mojtaba-arvin/ghif/actions/runs/49269453690). API digest: `sha256:3910b07c9a92cb9b5f53bb239a91a4970c10b66f29c47732134cfc293df718a9`; worker digest: `sha256:f152cec60de9275652c60de35799af4f4c7915319d32f16f3885ffa170f69cff`. GitHub attestations: [API #80927175](https://github.com/mojtaba-arvin/ghif/attestations/80927175), [worker #80927326](https://github.com/mojtaba-arvin/ghif/attestations/80927326). Both multi-architecture image builds, immutable digest publication, SBOM/provenance and attestations passed. This is an unreleased main snapshot, not a SemVer release.
- Previous implementation snapshot: PR #264 source `a25762e7616a03d93437b8b7c3df794f5d84f317` passed in run [#49124634485](https://github.com/mojtaba-arvin/ghif/actions/runs/49124634485), with API digest `sha256:8821040f0598718bb2082ab917644fbed5d1bf01ca92d5f504d6d403b1f7610b`, worker digest `sha256:b17744afe76969ce1cfe42aa8ed42848191abf23149927372a8430647a85edd9`, and attestations [API #80585963](https://github.com/mojtaba-arvin/ghif/attestations/80585963) and [worker #80586043](https://github.com/mojtaba-arvin/ghif/attestations/80586043).
- No GitHub Releases are currently published. The existing release surface is the `publish-containers.yml` GHCR workflow: `main` and immutable `sha-<full-commit>` tags on main pushes, plus SemVer OCI tags when an explicit `v*` tag is published. [RELEASE_POLICY.md](operations/RELEASE_POLICY.md) records the current unreleased snapshot and release decision gate; no product version or release tag is inferred from API/schema versions or image labels.
- The paired backup/restore and tombstone replay CI drill is verified, but production RPO/RTO, live provider dispatch, provider-side erasure, off-host backup expiry, real SMS/APNs/FCM delivery, and production traffic remain unverified.
