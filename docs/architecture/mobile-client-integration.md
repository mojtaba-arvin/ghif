# Ghif mobile client integration architecture

- Status: Accepted architecture; auth/device API `1.0.0` is stable under [#174](https://github.com/mojtaba-arvin/ghif/issues/174), with Android fixture pin update merged in PR #294 and iOS package pin update pending PR #285. Stable telemetry `1.0.0` candidate is in Draft PR #295 under [#175](https://github.com/mojtaba-arvin/ghif/issues/175); Android queue/sender #280 and iOS sender #281 are merged, with stable telemetry client pins following publication. Client integrations remain optional/manual and do not gate local recording.
- Owners: Ghif owns server identity, device, event and KPI contracts; Android/iOS repositories own branded build configurations and client adapters.
- Contract boundary: Remote Vault remains independent and optional.

## Context

Ghif already owns phone identity, OTP challenges, sessions/refresh rotation and device registration. Android and iOS are independent products with local-first behavior. They need a stable, documented API surface and product telemetry without coupling to Ghif SQL models or treating Remote Vault as an identity provider.

## Decision

### System ownership

| Capability | Owner | Contract boundary |
|---|---|---|
| Phone identity, OTP, sessions, refresh/revocation | Ghif | Versioned mobile-facing HTTP API |
| Device ownership, registration and revocation | Ghif | Authenticated, idempotent device API |
| Recording metadata and remote lifecycle | Ghif | Existing Ghif APIs; Remote Vault only where explicitly adopted |
| Mobile app UI, branding, permissions and local media | Android/iOS | Platform-specific app shell |
| Capture/import and local media lifecycle | Android/iOS SDK/core | Provider-neutral local interfaces |
| Product events, deduplication, retention and KPI formulas | Ghif | Versioned privacy-minimized event contract |
| Push registration and delivery orchestration | Ghif + platform apps | Optional APNs/FCM token lifecycle |
| Remote backup/restore interoperability | Remote Vault Contract | Separate, independently versioned optional API |

Ghif must not own mobile source code, package identifiers, UI resources or platform SDK implementation details. Mobile apps must not depend on Ghif database models, internal Go packages or undocumented route behavior.

### Mobile identity and device API

Publish a canonical versioned client contract covering:
- OTP challenge request and verification.
- Session refresh, inspection, logout and revocation.
- Device registration, listing and revocation.
- Validation, authentication, rate-limit and anti-enumeration error semantics.
- Idempotency and stable app-installation identity.
- Account deletion and session/device invalidation behavior.

Reuse the current identity/device domain services and authorization boundaries. Do not introduce a second identity store. OTP provider credentials remain server-side; apps receive only public endpoint/client configuration. A device identity is an app installation, not an IMEI, serial number, phone number or advertising ID.

### Stable mobile auth/device contract

The published OpenAPI contract is `docs/contracts/MOBILE_CLIENT_API_V1.yaml` version stable `1.0.0`, merged in Ghif PR #291 at immutable source commit `bd7773158754db477eca896da1f47b0eb8ffbf02`. It defines the deployment/runtime configuration extension and an additive-only compatibility rule: existing `/v1` operations and semantics remain stable; incompatible changes require a new major path.

Android's isolated Ghif adapter and shared deterministic fixture conformance are merged in Android PRs #264/#271; the stable fixture pin update is merged in Android PR #294. The iOS OTP/session/device adapter is merged in iOS PR #278; the stable package pin update is pending iOS PR #285. The adapters remain optional and are not enabled from production UI by default.

Identity is disabled by default. An operator must explicitly set `GHIF_AUTH_ENABLED` and configure PostgreSQL, independent 32-byte OTP and refresh peppers, an Ed25519 access-token signing key and key ID, issuer/audience, and owner-managed Kavenegar provider credentials/template. CI uses deterministic fake OTP delivery and never sends SMS. Mobile apps receive only the HTTPS API origin and public client configuration; server secrets never leave the backend. Access tokens last 15 minutes; refresh sessions last 30 days and rotate one-time opaque tokens. OTP challenges expire after five minutes, allow at most five attempts and enforce a 60-second resend cooldown. Public key discovery is `/.well-known/jwks.json`.


### Product telemetry and KPI contract

Mobile clients may emit an allowlisted, versioned event envelope with authenticated account/device ownership, event ID/idempotency, bounded client time metadata and a constrained property set. Ghif validates, deduplicates, retains and aggregates events.

The initial draft is published in [`docs/contracts/MOBILE_TELEMETRY_V1.yaml`](../contracts/MOBILE_TELEMETRY_V1.yaml), with the canonical strict event schema in [`MOBILE_TELEMETRY_EVENT_V1.schema.json`](../contracts/MOBILE_TELEMETRY_EVENT_V1.schema.json) and source/limitation-aware formulas in [`docs/analytics/KPI_DEFINITIONS.md`](../analytics/KPI_DEFINITIONS.md). It starts with five allowlisted events: `app_opened`, `recording_started`, `recording_saved`, `recording_failed` and `push_permission_changed`. The client cannot send account/device ownership, and event-specific property objects reject unknown keys.

The draft transport bounds are 50 events and 64 KiB per request; client offline queues are bounded to 500 events / 1 MiB / seven days and are never reattributed after account switching. The draft retention model is 90 days for raw events and 400 days for account-linked daily KPI contributions; account deletion removes both, and reporting derives totals from deletable contributions rather than irreversible counters. These values remain published as draft `1.0.0-draft.1` on `main`; stable `1.0.0` promotion is proposed in Draft PR #295. Android's bounded account-linked queue/authenticated batch sender is merged in Android PR #280; iOS's bounded queue/authenticated batch sender is merged in iOS PR #281. Both remain manual/opt-in, retain events unless exact event IDs are acknowledged, and are not wired into recording/import. Their stable version pins follow after PR #295 merges. The old stacked PR #273 is superseded by PR #295; do not promote the candidate until Android lifecycle/consent and iOS exact-version consumer conformance pass. Telemetry failure must not gate local recording or upload finalization.
The draft aggregate read endpoint is `GET /v1/telemetry/kpis`, protected by a separate operator-provisioned `GHIF_TELEMETRY_OPERATOR_KEY`. It exposes only bounded date/platform/app-version aggregates, never account or device dimensions; unavailable external/provider sources are omitted rather than represented as zero.

The initial KPI vocabulary must distinguish:
- Store-reported installs/downloads (external store source).
- Telemetry-observed first activation and authenticated active devices.
- Recording attempts, finalized local recordings where the client can safely report them, remote upload/sync outcomes.
- Push-token registration and provider delivery outcomes where authoritative receipts exist.
- Retention cohorts based on explicitly defined activity windows.

A first telemetry event is not proof of an app-store install. A client event saying recording completed is not proof that both call participants were captured. Server upload acceptance and processing completion are distinct states.

### Privacy and reliability invariants

Never ingest phone numbers, contact names, call audio, transcripts, raw local filenames, signed media URLs, access tokens, advertising IDs or unrestricted high-cardinality attributes as analytics properties. Prefer opaque IDs and bounded enumerations.

Events must be authenticated, tenant/device scoped, size/rate limited, idempotent and safe under duplicate, delayed and out-of-order delivery. Client queues must be bounded and retryable. Telemetry outage must never block recording, upload finalization, playback or deletion.

Account deletion and retention policies must specify raw-event erasure, aggregate handling and audit evidence. A privacy-safe event envelope is a separate domain from recording bytes and Remote Vault upload metadata.

### Push and optional integrations

APNs and FCM registration are optional capabilities. Notification permission denial, token rotation, invalid token and provider outage must be handled without disabling core app behavior. Push is a delivery channel, not the source of truth for account or recording state.

Remote Vault remains a separate public contract for optional backup/restore. It does not own OTP issuance, Ghif account identity, analytics, push, subscription or app branding. This architecture does not require changes to the Remote Vault contract repository.

## Alternatives considered

- **Make mobile apps call internal Ghif routes/models:** rejected because it creates an undocumented, fragile coupling.
- **Extend Remote Vault with Ghif identity and analytics:** rejected because that contract is provider-neutral recording backup/restore and explicitly excludes credential issuance and product-specific details.
- **Use a third-party analytics provider as the source of truth:** deferred; Ghif should first own the minimal KPI semantics and privacy boundary. External dashboards can consume aggregates later.
- **Require telemetry or push for product operation:** rejected because offline/local workflows must survive network/provider failure.

## Consequences

- Ghif becomes the authoritative source for account/device lifecycle and first-party product KPI definitions.
- Android and iOS can share API/event semantics while keeping platform-specific implementations independent.
- Existing Ghif API routes must remain backward compatible; new mobile contracts should reuse existing domain services.
- Remote Vault conformance/versioning remains an independent track; it is not a prerequisite for mobile OTP or telemetry.
- Store install attribution, real SMS delivery, APNs/FCM delivery and production dashboards require separate authoritative sources/evidence.

## Validation

- Contract tests exercise both Android and iOS client fixtures against the documented API/event schema.
- Disposable PostgreSQL tests cover ownership, OTP/session lifecycle, idempotency, replay/rate limits, deduplication, ordering and deletion/retention.
- Synthetic KPI fixtures prove aggregation formulas and data-source distinctions.
- Mocks and CI do not prove real SMS, APNs/FCM delivery, store install attribution or production deployment.

## Revisit conditions

Revisit when platform clients establish a required API operation not covered here, a privacy/legal review changes event collection, or Remote Vault publishes a stable version requiring a separately reviewed client adoption decision.