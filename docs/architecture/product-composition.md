# Architecture Decision: Ghif product composition with VoxPipe

- **Status:** Accepted
- **Date:** 2026-12-14
- **Decision owner:** Ghif
- **Tracking:** [#306](https://github.com/mojtaba-arvin/ghif/issues/306)
- **Supersedes:** None

## Context

Ghif, VoxPipe, Android, and iOS are separate repositories with different runtime and ownership responsibilities. The product needs to be runnable and testable as one local experience without turning those repositories into a monorepo, coupling mobile clients to engine internals, sharing databases, or making external provider credentials a prerequisite.

The existing Ghif Compose stack and VoxPipe standalone quickstart remain valuable independent workflows. A product composition must add a higher-level orchestration layer rather than replace either repository's own runtime.

## Decision

### 1. Product and component ownership

| Component | Owns | Must not own |
|---|---|---|
| Ghif product core | Accounts, sessions, devices, recording metadata, upload/source-media lifecycle, deletion orchestration, processing job projection, stable user-facing results | VoxPipe internal job tables, engine implementation, provider-specific mobile behavior |
| Android app | Native Android UX, permissions, recording lifecycle, local queue, Ghif API client | VoxPipe API/DB access or provider credentials |
| iOS app | Native iOS UX, permissions, recording lifecycle, local queue, Ghif API client | VoxPipe API/DB access or provider credentials |
| VoxPipe | Independent ingestion/processing engine, its durable jobs, engine/provider adapters, engine-owned result and retention evidence | Ghif accounts, mobile sessions, Ghif DB access, mobile UI |
| Remote Vault | Optional backup/restore and recovery contract | Primary recording, upload, processing, or mobile API |
| Shared libraries/contracts | Versioned schemas, generated clients, validation and conformance fixtures | Hidden runtime coupling or shared mutable state |

Ghif is the product control plane. VoxPipe is an independently deployable capability behind a versioned service boundary. Android and iOS remain independent native consumers of Ghif.

### 2. Contract boundaries

The following contracts are separate and independently versioned:

1. **Ghif Mobile Client API** — authentication/session, account/device ownership, recording lifecycle, upload, status and user-facing results. Use the stable published Ghif API contract tracked by [#174](https://github.com/mojtaba-arvin/ghif/issues/174).
2. **VoxPipe Consumer API** — service-to-service ingestion/dispatch, processing status, result retrieval, capabilities, errors and idempotency. Ghif pins the published VoxPipe contract and required capabilities; it does not depend on VoxPipe implementation packages or tables.
3. **Remote Vault Contract** — backup/restore only. It is optional and is not on the critical path for the local product flow.
4. **Ghif Brand Profile** — shared product identity and asset metadata for native packaging, tracked independently by [#208](https://github.com/mojtaba-arvin/ghif/issues/208).
5. **Telemetry contract** — optional privacy-safe analytics, separately gated by [#175](https://github.com/mojtaba-arvin/ghif/issues/175); analytics availability must not block recording or processing.

Mobile clients call Ghif only. Ghif owns a stable result projection so VoxPipe can be upgraded or replaced without requiring mobile contract changes.

### 3. Data and security boundaries

- Ghif and VoxPipe keep separate PostgreSQL databases, credentials, migrations, backups, and persistent volumes.
- No cross-repository SQL, direct table reads, shared database, or shared mutable filesystem is permitted.
- Ghif owns the original media object and verifies owner/device, media type, size, and content hash before dispatch.
- Ghif streams verified bytes to VoxPipe through the Consumer API with bounded memory. It does not hand VoxPipe a client-controlled URL/object key or forward an end-user JWT.
- Service-to-service authentication is least-privilege. The Ghif-to-VoxPipe tenant mapping is explicit; equality of account UUIDs and tenant UUIDs must never be assumed.
- Credentials are injected at runtime, scoped to local development where applicable, and never committed or printed. Invalid auth, tenant mapping, or contract versions fail closed with sanitized diagnostics.
- Ghif owns the user-facing projection of processing status/results. Provider/internal identifiers are not exposed as mobile API fields unless explicitly part of the stable Ghif contract.
- Deletion fencing and local erasure claims remain precise. Local VoxPipe absence does not prove external provider deletion or backup expiry; retain truthful states such as `provider_pending` and `retention_exception`.

### 4. Local product composition

Ghif owns a separate product-level Compose entry point (proposed path: `compose.product.yaml`). It composes services from the sibling Ghif and VoxPipe checkouts; it does not copy their source trees or replace their standalone Compose files.

The intended logical service set is:

- `ghif-api`
- `ghif-worker`
- `ghif-postgres`
- `ghif-minio` (or the existing Ghif object-store service)
- `voxpipe-api`
- `voxpipe-worker`
- `voxpipe-postgres`

An optional retrieval/accelerator service is added only if required by the accepted local VoxPipe profile. It is not assumed to be a mandatory service.

Composition rules:

- Use unique service names, Compose project/network names, ports, and volume names to avoid collisions with standalone stacks.
- Keep the two databases and data volumes separate.
- Use explicit health/readiness dependencies; service-started is not equivalent to service-ready.
- Put VoxPipe API/worker on a private internal product network. Expose only Ghif's user-facing API to the host by default. Any VoxPipe debug exposure is opt-in and local-only.
- Keep local object storage access explicit and scoped; do not share its database or internal filesystem with VoxPipe.
- Do not require cloud accounts, paid model/provider credentials, Remote Vault, or production secrets for local development.
- Preserve both repositories' standalone Compose and quickstart paths.

Docker Compose runs backend services, databases, object storage, and the engine. It does not run Android or iOS as containers.

### 5. Native app runtime and local endpoints

Android and iOS are built and run natively on the host:

- Android Emulator uses its host-gateway address where required (commonly `10.0.2.2`); the app still calls only Ghif.
- iOS Simulator uses a host-reachable local endpoint; physical devices use an explicitly configured LAN endpoint.
- Endpoint configuration is supplied through build variants/runtime configuration and is never hardcoded as a production endpoint.
- Native app recording/permission paths are tested separately on their actual platforms after the backend vertical slice is stable.

### 6. Engine reuse and future shared projects

Do not create a generic engine registry, universal engine runtime, or plugin platform before the first working VoxPipe integration proves the pattern.

A future shared capability belongs in one of these forms:

- a library/SDK for reusable code with no independent operational lifecycle;
- a versioned contract/schema package for stable inter-repository communication;
- a development/CI tool for validation and conformance;
- an independently deployed service only when it needs separate scaling, resource isolation, release cadence, or operational ownership.

A future engine registry may be considered after a second real engine integration demonstrates repeated needs. Until then, keep the integration surface deliberately small: engine identity/version, contract version, declared capabilities, request/result schema, auth profile, job lifecycle, retry semantics, and health/readiness.

### 7. Evidence levels

These are three different acceptance levels and must never be conflated:

1. **Fake-provider tests** — deterministic Ghif tests proving Ghif worker, durable job, persistence, and result behavior against a fake adapter. Existing [#45](https://github.com/mojtaba-arvin/ghif/issues/45) coverage is reused.
2. **Local VoxPipe integration** — the composed local stack calls the actual VoxPipe HTTP Consumer API and separate VoxPipe database. CI uses a deterministic, local, credential-free speech/test runtime; the test must state whether it proves ingestion only or transcript generation. This is the core product integration goal.
3. **External-provider acceptance** — credentialed dispatch against an operator-controlled deployment with real owner-managed credentials and test-tenant mapping. Existing [#91](https://github.com/mojtaba-arvin/ghif/issues/91) remains the separate gate. It is not required for local self-hosted development.

No test may claim more than its evidence demonstrates.

### 8. Delivery sequence

1. Add the product Compose composition with isolated service/database/network identities.
2. Pin and connect Ghif to the published VoxPipe Consumer API using local service authentication and explicit tenant mapping.
3. Add disposable local identity/device/test-tenant bootstrap without reusable secrets.
4. Prove a single end-to-end vertical slice: synthetic WAV -> Ghif validation/storage -> durable job -> actual local VoxPipe HTTP API -> persisted processing state/result -> authenticated Ghif result projection.
5. Inject worker/API restarts and transient failures; verify idempotency, bounded retry, recovery, tenant isolation, and deletion fencing.
6. Complete Android's native Ghif consumer flow using its existing integration work ([Android #243](https://github.com/mojtaba-arvin/android-sim-call-recorder/issues/243)).
7. Complete iOS's native Ghif consumer flow using its existing integration work ([iOS #248](https://github.com/mojtaba-arvin/ios-sim-call-recorder/issues/248)).
8. Add product quickstart, troubleshooting, and CI evidence. Expand to additional engines only after this composition is proven.

The core local product flow does not wait for Remote Vault, production branding inputs, paid external providers, or production deployment credentials. Those remain independent acceptance gates where applicable.

## Consequences

### Positive

- One local backend stack represents the integrated product while each repository remains independently buildable and deployable.
- Mobile clients remain stable while processing engines evolve.
- Database, tenant, credential, and media ownership remain explicit.
- CI can prove the local product boundary without paid services or production secrets.
- Future engines have a clear admission test instead of being added as ad hoc dependencies.

### Costs and trade-offs

- The product Compose file must coordinate two source trees and their health/readiness semantics.
- Local service-to-service authentication and tenant mapping need an explicit development bootstrap.
- Cross-repository contract changes require coordinated issues/PRs and exact-version conformance.
- Native Android/iOS acceptance requires host platform toolchains and cannot be fully replaced by Docker CI.

## Implementation tracking

- Umbrella: [GHif #306](https://github.com/mojtaba-arvin/ghif/issues/306)
- Compose: [GHif #307](https://github.com/mojtaba-arvin/ghif/issues/307)
- VoxPipe Consumer API: [GHif #308](https://github.com/mojtaba-arvin/ghif/issues/308)
- Local identity/tenant bootstrap: [GHif #309](https://github.com/mojtaba-arvin/ghif/issues/309)
- Local end-to-end and recovery: [GHif #310](https://github.com/mojtaba-arvin/ghif/issues/310)
- Developer workflow: [GHif #311](https://github.com/mojtaba-arvin/ghif/issues/311)
- Android consumer: [Android #243](https://github.com/mojtaba-arvin/android-sim-call-recorder/issues/243)
- iOS consumer: [iOS #248](https://github.com/mojtaba-arvin/ios-sim-call-recorder/issues/248)
- External provider qualification: [GHif #91](https://github.com/mojtaba-arvin/ghif/issues/91)
