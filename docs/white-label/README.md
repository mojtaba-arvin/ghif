# Ghif white-label brand profile contract

**Contract:** `ghif.brand-profile/v1`

**Owner:** Ghif
**Consumers:** `android-sim-call-recorder` and `ios-sim-call-recorder`

This is the canonical, versioned build-time contract for the Ghif product identity. Mobile repositories own their build systems and validate the profile; they must not invent production identifiers or copy divergent brand values into separate documentation.

## Ownership boundaries

| Concern | Owner |
|---|---|
| Product display name, approved palette, logos and app icon source assets | Ghif |
| Canonical profile schema, revision and public runtime configuration | Ghif |
| Android application ID, launcher resource packaging, Gradle flavor | Android consumer validates/packages |
| iOS bundle ID, App Group, Keychain/background-session namespaces, entitlements and Xcode scheme | iOS consumer validates/packages |
| OTP, sessions, device ownership/revocation, telemetry and KPI APIs | Ghif backend contracts |
| Optional backup/restore HTTP protocol and vectors | Remote Vault Contract |
| Signing identities, keystores, Apple team, store accounts and private credentials | Release owner; never part of this profile |

A white-label build is a packaging capability, not proof of backend conformance, store approval, carrier compatibility or production readiness.

## Profile shape

The cross-platform identity contract is defined by [brand-profile.schema.json](./brand-profile.schema.json). Android build-time optional packaging is defined separately by [android-capability-profile.schema.json](./android-capability-profile.schema.json) and the generated [android-capability-profile.json](./android-capability-profile.json), pinned to the same immutable Ghif commit. Keeping this platform-specific companion separate preserves the existing `ghif.brand-profile/v1` contract for iOS and other consumers.

A production brand profile must provide:

- Stable profile revision and brand ID.
- A display name no longer than 30 printable characters (shared Android/iOS limit).
- Distinct Android application ID and iOS bundle ID, App Group, Keychain service and background upload-session identifier. The iOS Share Extension ID is derived as `<bundleId>.share`.
- One palette expressed as opaque `#RRGGBB` values.
- Versioned Android and iOS ZIP archive paths, in-archive resource locations, and SHA-256 digests of the exact archive bytes.
- Optional public Ghif API origin and public client ID.
- Independent feature switches for identity/device, telemetry, push and Remote Vault.

The schema deliberately does not contain signing keys, OTP secrets, bearer tokens, private API credentials, APNs private keys or store credentials.

## Consumer mapping

### Android

The Android Gradle flavor currently accepts these properties:

| Profile field | Gradle property |
|---|---|
| `platforms.android.applicationId` | `ghifApplicationId` |
| `displayName` | `ghifAppName` |
| `palette.primary` | `ghifBrandPrimary` |
| `palette.onPrimary` | `ghifBrandOnPrimary` |
| `palette.secondary` | `ghifBrandSecondary` |
| `assets.android.archivePath` | Resolved from the pinned Ghif repository commit; verify SHA-256 before extraction |
| `assets.android.resourceDirectory` | `ghifBrandResDir` (path inside the verified archive) |
| `runtime.ghifApiBaseUrl` | `ghifApiBaseUrl` |
| `runtime.ghifClientId` | `ghifClientId` |

The standalone flavor must remain buildable without this profile. A Ghif flavor must fail closed if its identity, palette or launcher resources are absent or invalid.

The Android capability companion currently exposes only the optional Shizuku packaging switch. The schema default is `false`; the current canonical Ghif host profile explicitly sets `capabilities.shizuku.packaged` to `true` to preserve the existing Shizuku-enabled host experience. Setting it to `false` is a valid future profile selection, but the current Android host implementation must reject it until its Shizuku UI and dependency are fully optional. `runtimeOptInRequired` is fixed to `true`: packaging never grants Shizuku authorization or starts capture. Consumers must read both profile files from the same pinned Ghif commit and reject a mismatched `brandProfileRevision`.

### iOS

The iOS XcodeGen Ghif configuration accepts:

| Profile field | Environment variable |
|---|---|
| `platforms.ios.bundleIdentifier` | `GHIF_BUNDLE_IDENTIFIER` |
| `displayName` | `GHIF_DISPLAY_NAME` |
| `platforms.ios.appGroupIdentifier` | `GHIF_APP_GROUP_IDENTIFIER` |
| `platforms.ios.keychainService` | `GHIF_REMOTE_VAULT_KEYCHAIN_SERVICE` |
| `platforms.ios.backgroundSessionIdentifier` | `GHIF_REMOTE_VAULT_BACKGROUND_SESSION_IDENTIFIER` |
| `palette.primary` | `GHIF_ACCENT_COLOR_HEX` |
| `assets.ios.archivePath` | Resolved from the pinned Ghif repository commit; verify SHA-256 before extraction |
| `assets.ios.assetCatalogPath` | Path inside the verified iOS archive |

The iOS standalone scheme must remain independent of Ghif settings. App Group, Keychain and background-session namespaces must not collide with standalone identifiers.

## Optional service configuration

Ghif identity/device APIs, telemetry, push and Remote Vault are separate capabilities. A client may enable each independently. Disabling any remote capability must not disable local recording, consent, playback, export, local storage or deletion.

Remote Vault is not the Ghif login or analytics API. Its base URL/version is configured separately from `runtime.ghifApiBaseUrl`; it remains disabled unless explicitly enabled and pinned to a contract revision. Do not claim stable-v1 conformance while the independent contract is still draft.

## Asset distribution and integrity

The profile and its archives are published from the same immutable Ghif Git commit. Consumers must pin that commit SHA; never fetch an archive from a moving `main` URL after reading the profile.

- `assets.android.archivePath` and `assets.ios.archivePath` are repository-relative paths to ZIP files at that exact commit.
- `assets.*.sha256` is the lowercase hexadecimal SHA-256 digest of the complete ZIP file bytes exactly as downloaded, before extraction. It is not a digest of extracted files, a directory listing, or a normalized tree.
- Verify the digest before opening or extracting the archive. Reject absolute paths, `..` traversal, duplicate normalized paths, symlinks, encrypted entries and entries that escape the destination directory. Apply bounded archive-size and expanded-size limits.
- `resourceDirectory` and `assetCatalogPath` are paths relative to the root of their respective extracted ZIP archives.
- Archive paths and bytes are immutable once referenced by a published profile revision. A changed asset bundle requires a new archive path and profile revision (and therefore a new digest).
- Keep source assets in a reviewed Ghif-owned directory and distribute immutable, versioned archives or pinned repository revisions.
- Android must supply adaptive launcher foreground/background and density fallback resources.
- iOS must supply a valid app icon asset catalog, including an opaque 1024×1024 universal PNG.
- CI-only neutral icons and example IDs are test fixtures only; they must never be published as production brand assets.
- Never store generated signing material or private credentials beside brand assets.

## Current publication status

The product owner delegated the product identity decision on 2026-12-16. The selected identity, candidate platform namespaces and release boundaries are recorded in [BRAND_DECISION.md](./BRAND_DECISION.md). The source mark is maintained at [assets/brand/ghif-mark.svg](../../assets/brand/ghif-mark.svg).

The deterministic generator at `scripts/generate_white_label_assets.py` creates Android adaptive/density launcher resources, an opaque iOS 1024×1024 app icon catalog, reproducible platform ZIP archives and the canonical `brand-profile.json` with SHA-256 digests. Profile revision `2026.12.1` and both archives are published together at immutable Ghif commit `4eb74d58a70a7996153b8bffe8316c5f9430c0a7`. The post-merge generator/contract workflow passed without generated-file drift; generated binaries remain reproducible and are not hand-edited.

Android's real profile-driven Ghif debug build passed in Android PR #324; iOS's real profile-driven simulator build and XCTest on iPhone 16 and iPhone 16 Pro passed in iOS PR #294. Both consumer PRs are merged. The standalone application identities and offline path remain independent; identity/device, telemetry, push and Remote Vault default to disabled.

The selected identifiers are candidate build values, not proof of Google Play or Apple Developer registration. Signing identities, store accounts and private credentials remain release-owner responsibilities. Shared mobile profile/asset acceptance is complete in Ghif [#208](https://github.com/mojtaba-arvin/ghif/issues/208).
